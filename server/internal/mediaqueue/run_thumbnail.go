package mediaqueue

import (
	"context"
	"errors"
	"path/filepath"
)

// runThumbnailBackfill gives a ready clip whose media is current the poster
// it lacks.
func (q *Queue) runThumbnailBackfill(ctx context.Context, claim *Claim) error {
	id, row := claim.ID, &claim.Row
	return q.withRunWorkspace(ctx, claim, "thumbnail", func(w *runWorkspace) error {
		mediaPath, durationMs, err := q.materializeEffectiveMedia(ctx, claim, w.workDir)
		if err != nil {
			return err
		}
		if err := q.ensureStillPresent(ctx, claim); err != nil {
			return err
		}
		outcome, poster, err := q.extractPosterBestEffort(ctx, mediaPath, w.workDir, durationMs)
		if err != nil {
			return err
		}
		switch outcome {
		case posterTransientError:
			return errors.New("Thumbnail extraction failed transiently")
		case posterPermanentEmpty:
			return abortUnless(q.finishThumbnailBackfill(ctx, claim, true))
		}
		thumb, err := q.publishRunThumbnail(ctx, claim, w, poster)
		if err != nil {
			return err
		}
		if err := abortUnless(q.commitThumb(ctx, claim, thumb)); err != nil {
			return err
		}
		w.retain(thumb.ThumbKey)
		if err := abortUnless(q.finishThumbnailBackfill(ctx, claim, false)); err != nil {
			return err
		}
		q.hub.PublishUpsert(ctx, row.AuthorID, id)
		return nil
	})
}

// materializeEffectiveMedia fetches what viewers play: the committed cut,
// or the source when the clip is not trimmed.
func (q *Queue) materializeEffectiveMedia(ctx context.Context, claim *Claim, workDir string) (string, int64, error) {
	row := &claim.Row
	if err := abortUnless(q.commitStage(ctx, claim, "downloading", nil)); err != nil {
		return "", 0, err
	}
	if row.CutKey != nil {
		path := filepath.Join(workDir, "media.mp4")
		if err := q.storage.Clips.DownloadToFile(*row.CutKey, path); err != nil {
			return "", 0, err
		}
		switch {
		case row.DurationMs != nil:
			return path, *row.DurationMs, nil
		case row.SourceDurationMs != nil:
			return path, *row.SourceDurationMs, nil
		}
		probe, err := q.tools.ProbeMedia(ctx, path)
		if err != nil {
			return "", 0, err
		}
		return path, probe.DurationMs, nil
	}

	if row.SourceKey == nil {
		return "", 0, errors.New("Clip is missing source media")
	}
	path := filepath.Join(workDir, "source")
	if err := q.storage.Clips.DownloadToFile(*row.SourceKey, path); err != nil {
		return "", 0, err
	}
	var sourceDurationMs int64
	if row.SourceDurationMs != nil {
		sourceDurationMs = *row.SourceDurationMs
	} else {
		probe, err := q.tools.ProbeMedia(ctx, path)
		if err != nil {
			return "", 0, err
		}
		sourceDurationMs = probe.DurationMs
	}
	cut, err := trimRange(row, sourceDurationMs)
	if err != nil {
		return "", 0, err
	}
	if cut != nil {
		return "", 0, errors.New("Trimmed clip is missing its committed cut")
	}
	if row.DurationMs != nil {
		return path, *row.DurationMs, nil
	}
	return path, sourceDurationMs, nil
}
