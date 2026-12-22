package uploads

import (
	"context"
	"errors"
	"io"
	"mime"
	"os"
	"path/filepath"

	"github.com/elster-works/funkbild/server/internal/auth"
	"github.com/elster-works/funkbild/server/internal/clips"
	"github.com/elster-works/funkbild/server/internal/httpx"
	"github.com/elster-works/funkbild/server/internal/media"
)

// ImageEdit is a replaceClipImage request.
type ImageEdit struct {
	SourceVersion string
	ContentType   string
	// ContentLength is the declared body length, -1 when unknown.
	ContentLength int64
	Body          io.Reader
}

// ReplaceImage replaces a ready screenshot's source with an edited PNG and
// regenerates its thumbnail and BlurHash.
func (s *Service) ReplaceImage(ctx context.Context, clipID string, viewer *auth.User, edit ImageEdit) (*clips.Clip, error) {
	limits := s.deps.Config.UploadLimits()
	// Reject a declared oversize before the database read. The streaming
	// copy enforces the same limit for unknown or understated lengths.
	if edit.ContentLength > limits.ScreenshotMaxBytes {
		return nil, httpx.PayloadTooLarge("Request body is too large")
	}
	row, err := clips.LoadMutable(ctx, s.deps.Pool, clipID, viewer, clips.MutationRule{Statuses: []string{clips.StatusReady}})
	if err != nil {
		return nil, err
	}
	if row.MediaKind != clips.MediaImage || row.SourceKey == nil {
		return nil, httpx.BadRequest("This operation requires a screenshot")
	}
	if row.Encoding || clips.AssetVersion(*row.SourceKey) != edit.SourceVersion {
		return nil, clipSourceChanged()
	}
	if mediaType, _, err := mime.ParseMediaType(edit.ContentType); err != nil || mediaType != media.ContentTypePNG {
		return nil, httpx.UnsupportedMediaType("Expected an image/png request body")
	}
	sizeMessage := "Expected a PNG image up to " + mib(limits.ScreenshotMaxBytes) + " MiB"
	if edit.ContentLength == 0 || edit.Body == nil {
		return nil, httpx.BadRequest(sizeMessage)
	}
	dir, err := s.deps.Storage.MakeMediaWorkDir("screenshot")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir) //nolint:errcheck

	inPath := filepath.Join(dir, "upload.png")
	size, err := receiveFile(inPath, edit.Body, limits.ScreenshotMaxBytes)
	switch {
	case err != nil && (ctx.Err() != nil || isBodyReadError(err)):
		return nil, interrupted()
	case err != nil:
		return nil, err
	case size == 0:
		return nil, httpx.BadRequest(sizeMessage)
	case size > limits.ScreenshotMaxBytes:
		return nil, httpx.PayloadTooLarge(sizeMessage)
	}

	image, err := s.deps.Tools.PrepareScreenshot(ctx, inPath, media.ContentTypePNG, dir, media.ScreenshotLimits{
		MaxBytes:  limits.ScreenshotMaxBytes,
		MaxPixels: limits.ScreenshotMaxPixels,
	})
	if err != nil {
		if ctx.Err() != nil {
			return nil, interrupted()
		}
		// Image jobs share a few slots; a full queue is the server being
		// busy, not a bad image.
		if errors.Is(err, media.ErrBusy) {
			busy := httpx.TooManyRequests(5)
			busy.Message = "Too many images are being processed"
			return nil, busy
		}
		return nil, httpx.BadRequest("Invalid screenshot").WithCause(err)
	}

	return s.publishEdit(ctx, row, mediaEdit{jpegPath: image.ThumbnailPath, blurHash: image.BlurHash, image: image})
}

// bodyReadError marks a failure to read the request body, as opposed to
// writing the file.
type bodyReadError struct{ err error }

func (e *bodyReadError) Error() string { return "read request body: " + e.err.Error() }
func (e *bodyReadError) Unwrap() error { return e.err }

func isBodyReadError(err error) bool {
	var target *bodyReadError
	return errors.As(err, &target)
}

// receiveFile streams body into path, reading at most limit+1 bytes so an
// oversized body is detected without reading the rest of it.
func receiveFile(path string, body io.Reader, limit int64) (int64, error) {
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
	if err != nil {
		return 0, err
	}
	tracked := &bodyReader{r: body}
	size, err := io.Copy(file, io.LimitReader(tracked, limit+1))
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil && tracked.err != nil {
		err = &bodyReadError{err: tracked.err}
	}
	return size, err
}
