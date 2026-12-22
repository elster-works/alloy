// Package imageupload handles temporary uploads of profile images and game artwork.
package imageupload

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"os"
	"strconv"

	"github.com/elster-works/funkbild/server/internal/httpx"
	"github.com/elster-works/funkbild/server/internal/media"
)

// File is a spooled upload with its declared media type.
type File struct {
	Path        string
	Size        int64
	ContentType string
}

func (f *File) Remove() {
	if f != nil && f.Path != "" {
		os.Remove(f.Path) //nolint:errcheck
		f.Path = ""
	}
}

// Spool consumes a bounded body or multipart field, keeping at most maxBytes+1
// on disk. Count the rest so a large part can still be replaced by a later one.
// The caller validates size and type in the order required by its endpoint.
func Spool(dir string, body io.Reader, declared string, maxBytes int64) (*File, error) {
	file, err := os.CreateTemp(dir, "funkbild-upload-*")
	if err != nil {
		return nil, fmt.Errorf("create upload file: %w", err)
	}
	size, err := io.Copy(file, io.LimitReader(body, maxBytes+1))
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err == nil && size > maxBytes {
		var rest int64
		rest, err = io.Copy(io.Discard, body)
		size += rest
	}
	if err != nil {
		os.Remove(file.Name()) //nolint:errcheck
		if errors.Is(err, io.ErrUnexpectedEOF) {
			return nil, httpx.BadRequest("Request body ended early").WithCause(err)
		}
		return nil, fmt.Errorf("receive upload: %w", err)
	}
	contentType, _, err := mime.ParseMediaType(declared)
	if err != nil {
		contentType = ""
	}
	return &File{Path: file.Name(), Size: size, ContentType: contentType}, nil
}

func TooLarge(label string, maxBytes int64) *httpx.Error {
	mb := strconv.FormatFloat(float64(maxBytes)/(1<<20), 'f', -1, 64)
	return httpx.PayloadTooLarge(label + " too large. Max " + mb + " MB")
}

// Transform validates the declared type and dimensions and writes a WebP
// in the requested frame. The caller removes the result after storing it.
func (f *File) Transform(ctx context.Context, tools *media.Tools, dir string, frame media.ImageTransform, log *slog.Logger) (string, error) {
	if f.Size == 0 {
		return "", invalid(media.ErrEmptyImage)
	}
	switch f.ContentType {
	case media.ContentTypeJPEG, media.ContentTypePNG, media.ContentTypeWebP:
	default:
		return "", httpx.UnsupportedMediaType("Unsupported image type")
	}
	header, err := media.ValidateImageFile(f.Path, f.ContentType, media.MaxImagePixels)
	switch err {
	case nil:
	case media.ErrEmptyImage, media.ErrUnsupportedImage, media.ErrImageTypeMismatch,
		media.ErrImageDimensions, media.ErrImageTooLarge:
		return "", invalid(err)
	default:
		return "", fmt.Errorf("validate image: %w", err)
	}

	out, err := os.CreateTemp(dir, "funkbild-asset-*.webp")
	if err != nil {
		return "", fmt.Errorf("create image output: %w", err)
	}
	out.Close()
	if err := tools.TransformImage(ctx, f.Path, header, out.Name(), frame); err != nil {
		os.Remove(out.Name()) //nolint:errcheck
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		if errors.Is(err, media.ErrBusy) {
			busy := httpx.TooManyRequests(5)
			busy.Message = "Too many images are being processed"
			return "", busy
		}
		log.Error("failed to process image", "err", err)
		return "", httpx.BadRequest("Could not process image").WithCode("invalid_image")
	}
	return out.Name(), nil
}

func invalid(err error) *httpx.Error {
	return httpx.BadRequest(err.Error()).WithCode("invalid_image").WithCause(err)
}
