package mediaqueue

import (
	"context"
	"os"
	"path/filepath"

	"github.com/elster-works/funkbild/server/internal/media"
	"github.com/elster-works/funkbild/server/internal/storage"
)

// screenshotFingerprint marks a committed screenshot; screenshots have no
// ladder, so nothing about the transcoding settings can make them stale.
const screenshotFingerprint = "screenshot:1"

// runImageProcessing decodes a screenshot upload, publishes the normalized
// PNG and its thumbnail, and commits them.
func (q *Queue) runImageProcessing(ctx context.Context, claim *Claim) error {
	id, runID, row := claim.ID, claim.RunID, &claim.Row
	return q.withRunWorkspace(ctx, claim, "screenshot", func(w *runWorkspace) error {
		if err := abortUnless(q.beginProcessing(ctx, claim)); err != nil {
			return err
		}
		path := filepath.Join(w.workDir, "image")
		if row.SourceKey != nil {
			if err := q.storage.Clips.DownloadToFile(*row.SourceKey, path); err != nil {
				return err
			}
		} else if err := q.downloadStaged(ctx, id, path, "screenshot"); err != nil {
			return err
		}
		if err := q.ensureStillPresent(ctx, claim); err != nil {
			return err
		}
		limits := q.config.UploadLimits()
		contentType := ""
		if row.SourceContentType != nil {
			contentType = *row.SourceContentType
		}
		outDir := filepath.Join(w.workDir, "out")
		if err := os.MkdirAll(outDir, 0o755); err != nil {
			return err
		}
		image, err := q.tools.PrepareScreenshot(ctx, path, contentType, outDir, media.ScreenshotLimits{
			MaxBytes: limits.ScreenshotMaxBytes, MaxPixels: limits.ScreenshotMaxPixels,
		})
		if err != nil {
			return err
		}
		if err := q.ensureStillPresent(ctx, claim); err != nil {
			return err
		}
		sourceKey := storage.RunScopedSourceKey(id, runID)
		thumbKey := storage.RunScopedThumbKey(id, runID)
		if err := w.reserve(ctx, sourceKey, thumbKey); err != nil {
			return err
		}
		if _, err := q.storage.Clips.UploadFromFile(image.PNGPath, sourceKey); err != nil {
			return err
		}
		if err := q.storage.PutClipThumbnail(ctx, q.tools, q.log, thumbKey, image.ThumbnailPath); err != nil {
			return err
		}
		if err := q.ensureStillPresent(ctx, claim); err != nil {
			return err
		}
		ready := &readyPatch{
			sourcePatch: sourcePatch{
				SourceKey:         sourceKey,
				SourceContentType: "image/png",
				SourceSizeBytes:   image.PNGBytes,
				Width:             image.Width,
				Height:            image.Height,
			},
			thumbPatch:        thumbPatch{ThumbKey: &thumbKey, ThumbBlurHash: new(image.BlurHash)},
			EncodeFingerprint: screenshotFingerprint,
		}
		if err := abortUnless(q.commitClipMediaReady(ctx, claim, ready, nil)); err != nil {
			return err
		}
		w.retain(&sourceKey, &thumbKey)
		q.hub.PublishUpsert(ctx, row.AuthorID, id)
		return nil
	})
}
