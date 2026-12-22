package storage

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"

	"github.com/elster-works/funkbild/server/internal/media"
)

func (s *Storage) mediaWorkRoot() string {
	return filepath.Join(s.Clips.Root(), ".media-work")
}

// MakeMediaWorkDir creates scratch space on the clips mount so uploads and
// the media queue can move files in and out by hardlink. The caller owns it.
func (s *Storage) MakeMediaWorkDir(label string) (string, error) {
	root := s.mediaWorkRoot()
	if err := os.MkdirAll(root, 0o755); err != nil {
		return "", err
	}
	return os.MkdirTemp(root, label+"-")
}

// ClearMediaWorkDirs removes scratch left by a killed process. The queue
// calls it on startup, before the upload routes can take requests.
func (s *Storage) ClearMediaWorkDirs() error {
	return os.RemoveAll(s.mediaWorkRoot())
}

// PutClipThumbnail stores the JPEG and its WebP variants under the caller's
// reservation for thumbKey. Variants are optional since the thumbnail route
// falls back to the JPEG. Cancellation still stops the media queue.
func (s *Storage) PutClipThumbnail(ctx context.Context, tools *media.Tools, log *slog.Logger, thumbKey, jpegPath string) error {
	if _, err := s.Thumbnails.UploadFromFile(jpegPath, thumbKey); err != nil {
		return err
	}
	if err := s.putThumbnailVariants(ctx, tools, thumbKey); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		log.Warn("could not write thumbnail variants", "key", thumbKey, "err", err)
	}
	return nil
}

func (s *Storage) putThumbnailVariants(ctx context.Context, tools *media.Tools, thumbKey string) error {
	stored, err := s.Thumbnails.LocalPath(thumbKey)
	if err != nil {
		return err
	}
	dir, err := s.MakeMediaWorkDir("thumb")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir) //nolint:errcheck
	variants, err := tools.ThumbnailVariants(ctx, stored, dir)
	if err != nil {
		return err
	}
	for _, variant := range variants {
		if _, err := s.Thumbnails.UploadFromFile(variant.Path, media.ThumbnailVariantKey(thumbKey, variant.Width)); err != nil {
			return err
		}
	}
	return nil
}
