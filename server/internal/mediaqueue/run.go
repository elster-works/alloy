package mediaqueue

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/elster-works/funkbild/server/internal/blurhash"
	"github.com/elster-works/funkbild/server/internal/clips"
	"github.com/elster-works/funkbild/server/internal/db"
	"github.com/elster-works/funkbild/server/internal/media"
	"github.com/elster-works/funkbild/server/internal/storage"
	"github.com/elster-works/funkbild/server/internal/uploads"
)

// trim is a source-time cut in milliseconds.
type trim struct{ startMs, endMs int64 }

// runMediaProcessing runs the full pipeline for one claimed clip: download
// the source, apply the owner's cut when there is one, publish the playable
// source or cut and the poster, then finish the encode ladder under the same
// lease.
func (q *Queue) runMediaProcessing(ctx context.Context, claim *Claim, settings media.Settings) error {
	if claim.isImage() {
		return q.runImageProcessing(ctx, claim)
	}
	return q.withRunWorkspace(ctx, claim, "media processing", func(w *runWorkspace) error {
		return q.runPipeline(ctx, claim, settings, w)
	})
}

func (q *Queue) runPipeline(ctx context.Context, claim *Claim, settings media.Settings, w *runWorkspace) error {
	id, row := claim.ID, &claim.Row
	if row.SourceContentType == nil || *row.SourceContentType != "video/mp4" {
		return errors.New("Recording is missing source content type")
	}
	contentType := *row.SourceContentType

	// Before the first stage is announced, which would otherwise show the
	// finished progress of the clip's previous encode.
	if err := abortUnless(q.beginProcessing(ctx, claim)); err != nil {
		return err
	}
	sourcePath, err := q.acquireSourceFile(ctx, claim, contentType, w.workDir)
	if err != nil {
		return err
	}
	if err := q.ensureStillPresent(ctx, claim); err != nil {
		return err
	}
	if err := abortUnless(q.commitStage(ctx, claim, "processing", nil)); err != nil {
		return err
	}

	probe, err := q.tools.ProbeMedia(ctx, sourcePath)
	if err != nil {
		return err
	}
	cutRange, err := trimRange(row, probe.DurationMs)
	if err != nil {
		return err
	}
	hardwareFailed := false
	// The frame-exact H.264 cut is the clip's canonical playback media and
	// the poster source. Renditions encode from the original with the same
	// range, so every published asset is a first-generation encode of the
	// source.
	cut, err := q.encodeAndPublishCut(ctx, claim, w, sourcePath, settings, probe, cutRange, func() { hardwareFailed = true })
	if err != nil {
		return err
	}
	if err := q.ensureStillPresent(ctx, claim); err != nil {
		return err
	}

	durationMs := probe.DurationMs
	if cut.durationMs != nil {
		durationMs = *cut.durationMs
	}
	sourceFPS := media.PersistedSourceFPS(probe.FPS)
	facts := media.FingerprintFacts{Height: probe.Height, SourceFPS: sourceFPS, SourceHDR: probe.HDR, TrimStartMs: row.TrimStartMs, TrimEndMs: row.TrimEndMs}
	ladder := claim.ladder(settings, facts)
	encoded, err := q.encodedRenditions(ctx, claim, settings, facts)
	if err != nil {
		return err
	}

	writer := &progressWriter{
		commit:      func(pct int) (bool, error) { return q.commitProgress(ctx, claim, pct) },
		onCommitted: func(pct int) { q.hub.PublishProgress(row.AuthorID, id, pct) },
		onError: func(err error) {
			if ctx.Err() == nil {
				q.log.Error("progress update failed", "clip", id, "err", err)
			}
		},
	}
	progress := newProgressTracker(missingSteps(ladder, encoded), writer.write)

	sourceKey, sourceSize, err := q.resolveSourceAsset(ctx, claim, w, sourcePath)
	if err != nil {
		return err
	}
	var waveformKey *string
	if probe.HasAudio() {
		waveformKey = row.WaveformKey
		if waveformKey == nil {
			key, err := q.publishWaveform(ctx, claim, w, sourcePath, probe.DurationMs)
			if err != nil {
				return err
			}
			waveformKey = &key
		}
	}

	source := &sourcePatch{
		SourceKey:         sourceKey,
		SourceContentType: contentType,
		SourceVideoCodec:  new(probe.VideoCodec),
		SourceAudioCodec:  db.NullIfEmpty(probe.AudioCodec),
		SourceCodecs:      db.NullIfEmpty(probe.SourceCodecs()),
		SourceFPS:         new(sourceFPS),
		SourceHDR:         probe.HDR,
		SourceSizeBytes:   sourceSize,
		SourceDurationMs:  new(probe.DurationMs),
		WaveformKey:       waveformKey,
		CutKey:            cut.key,
		CutCodecs:         cut.codecs,
		DurationMs:        new(durationMs),
		Width:             probe.Width,
		Height:            probe.Height,
	}
	if err := abortUnless(q.commitSource(ctx, claim, source)); err != nil {
		return err
	}
	w.retain(&sourceKey, waveformKey, cut.key)
	progress.complete(sourcePhaseCost)

	if err := q.ensureStillPresent(ctx, claim); err != nil {
		return err
	}
	// Publish the poster before the encode ladder so viewers see a real
	// thumbnail for the whole encode instead of only the BlurHash. A poster
	// the owner picked stays while the cut still shows its frame, and an
	// automatic one while only the ladder changes: the same frame under a new
	// URL would make every open page load it again. Otherwise extraction is
	// best effort: a first publish can proceed without a thumbnail, while a
	// re-run keeps an automatic thumbnail when no usable frame exists. A
	// re-trim already dropped any poster the new cut does not show.
	thumb := pickedPoster(row, cutRange, probe.DurationMs)
	if thumb == nil && claim.reusable(settings, facts) != nil {
		if previous := previousAutomaticPoster(row); previous.ThumbKey != nil {
			thumb = previous
		}
	}
	outcome := posterNotTried
	if thumb == nil {
		var poster *media.Poster
		outcome, poster, err = q.extractPosterBestEffort(ctx, cut.posterMediaPath, w.workDir, durationMs)
		if err != nil {
			return err
		}
		if outcome == posterFound {
			if thumb, err = q.publishRunThumbnail(ctx, claim, w, poster); err != nil {
				return err
			}
		} else {
			thumb = previousAutomaticPoster(row)
		}
	}
	// A clip with no usable frame is marked so the thumbnail backfill leaves
	// it alone. The ready commit writes the mark again: its source columns
	// reset it, and the backfill would otherwise repeat the same grabs after
	// every full run.
	if outcome == posterPermanentEmpty {
		thumb.ThumbFailedAt = new(time.Now())
	}
	if err := abortUnless(q.commitThumb(ctx, claim, thumb)); err != nil {
		return err
	}
	// A source-only draft can become ready and release its edit lock in
	// the same commit. There is no ladder to wait for.
	if row.SourceKey == nil && !claim.DeferRenditions {
		if err := abortUnless(q.commitPlayable(ctx, claim)); err != nil {
			return err
		}
	}
	w.retain(thumb.ThumbKey)
	q.hub.PublishUpsert(ctx, row.AuthorID, id)
	progress.complete(posterPhaseCost)

	renditions, err := q.encodeAndUploadRenditions(ctx, claim, w, sourcePath, ladder, encoded, settings, cutRange, durationMs, hardwareFailed, progress)
	if err != nil {
		return err
	}

	if err := q.ensureStillPresent(ctx, claim); err != nil {
		return err
	}
	if err := abortUnless(q.commitStage(ctx, claim, "finalizing", nil)); err != nil {
		return err
	}
	ready := &readyPatch{sourcePatch: *source, thumbPatch: *thumb, EncodeFingerprint: claim.fingerprint(settings, facts)}
	if err := abortUnless(q.commitClipMediaReady(ctx, claim, ready, renditions)); err != nil {
		return err
	}
	progress.complete(finalizePhaseCost)
	q.hub.PublishUpsert(ctx, row.AuthorID, id)
	return nil
}

// trimRange clamps the row's trim against the probed duration. Ingest-time
// trims are validated only against the client-declared duration, so the
// probed reality is the backstop here. A start beyond the media is a hard
// failure: silently publishing footage the uploader asked to cut would be
// worse than a failed clip.
func trimRange(row *MediaRow, sourceDurationMs int64) (*trim, error) {
	if row.TrimStartMs == nil || row.TrimEndMs == nil {
		return nil, nil
	}
	start := *row.TrimStartMs
	if start >= sourceDurationMs {
		return nil, errors.New("The trim range lies outside the media duration")
	}
	end := min(*row.TrimEndMs, sourceDurationMs)
	if end <= start {
		return nil, nil
	}
	return &trim{startMs: start, endMs: end}, nil
}

// pickedPoster is the poster the owner picked, while the cut still shows its
// frame.
func pickedPoster(row *MediaRow, cut *trim, sourceDurationMs int64) *thumbPatch {
	if row.ThumbKey == nil || row.ThumbTimeMs == nil {
		return nil
	}
	var start, end int64
	if cut != nil {
		start, end = cut.startMs, cut.endMs
	}
	if !clips.TrimShowsFrame(cut != nil, start, end, *row.ThumbTimeMs, sourceDurationMs) {
		return nil
	}
	return &thumbPatch{ThumbKey: row.ThumbKey, ThumbBlurHash: blurhash.Normalize(row.ThumbBlurHash), ThumbTimeMs: row.ThumbTimeMs}
}

// previousAutomaticPoster is what a re-run keeps when the cut has no usable
// frame: an automatic poster, which still matches the cut since a re-trim
// drops it. A picked poster that got here shows a frame the cut no longer
// has, so it goes.
func previousAutomaticPoster(row *MediaRow) *thumbPatch {
	if row.ThumbKey != nil && row.ThumbTimeMs == nil {
		return &thumbPatch{ThumbKey: row.ThumbKey, ThumbBlurHash: blurhash.Normalize(row.ThumbBlurHash)}
	}
	return &thumbPatch{}
}

// downloadStaged copies the most recent upload to the run workspace.
func (q *Queue) downloadStaged(ctx context.Context, clipID, path, kind string) error {
	ticket, err := uploads.SelectVideoTicket(ctx, q.pool, clipID, "")
	if err != nil {
		return err
	}
	if ticket == nil || ticket.StorageKey == "" {
		return fmt.Errorf("Uploaded %s is missing", kind)
	}
	key := ticket.StorageKey
	return q.storage.ForClipKey(key).DownloadToFile(key, path)
}

// acquireSourceFile materializes the committed or staged source in the work
// dir. Committed sources were normalized at first ingest; only a fresh
// upload needs the faststart check.
func (q *Queue) acquireSourceFile(ctx context.Context, claim *Claim, contentType, workDir string) (string, error) {
	rawPath := filepath.Join(workDir, "source")
	if err := abortUnless(q.commitStage(ctx, claim, "downloading", nil)); err != nil {
		return "", err
	}
	if key := claim.Row.SourceKey; key != nil {
		return rawPath, q.storage.Clips.DownloadToFile(*key, rawPath)
	}
	if err := q.downloadStaged(ctx, claim.ID, rawPath, "source"); err != nil {
		return "", err
	}
	return q.tools.FaststartPath(ctx, rawPath, filepath.Join(workDir, "source-faststart.mp4"), contentType)
}

// resolveSourceAsset reuses the committed source when there is one, and
// otherwise publishes the fresh upload under a run-scoped key.
func (q *Queue) resolveSourceAsset(ctx context.Context, claim *Claim, w *runWorkspace, sourcePath string) (string, int64, error) {
	row := &claim.Row
	if row.SourceKey != nil {
		if row.SourceSizeBytes != nil {
			return *row.SourceKey, *row.SourceSizeBytes, nil
		}
		info, err := os.Stat(sourcePath)
		if err != nil {
			return "", 0, err
		}
		return *row.SourceKey, info.Size(), nil
	}
	key := storage.RunScopedSourceKey(claim.ID, claim.RunID)
	size, err := w.upload(ctx, sourcePath, key)
	if err != nil {
		return "", 0, err
	}
	return key, size, nil
}

// publishWaveform writes the owner editor's waveform track once; trims keep
// the same source.
func (q *Queue) publishWaveform(ctx context.Context, claim *Claim, w *runWorkspace, sourcePath string, durationMs int64) (string, error) {
	out := filepath.Join(w.workDir, "waveform.m4a")
	if err := q.tools.ExtractWaveformAudio(ctx, sourcePath, out, durationMs); err != nil {
		return "", err
	}
	key := storage.RunScopedWaveformKey(claim.ID, claim.RunID)
	if _, err := w.upload(ctx, out, key); err != nil {
		return "", err
	}
	return key, nil
}

// cutResult is the published exact cut, or the original standing in for it.
type cutResult struct {
	key        *string
	durationMs *int64
	codecs     *string
	// posterMediaPath is the file posters are grabbed from: the cut, or the
	// source when there is none.
	posterMediaPath string
}

// encodeAndPublishCut encodes and uploads the frame-exact H.264 cut of a
// trimmed clip. Without a trim the original fills both roles.
func (q *Queue) encodeAndPublishCut(ctx context.Context, claim *Claim, w *runWorkspace, sourcePath string, settings media.Settings, probe *media.MediaProbe, cutRange *trim, onHardwareFailed func()) (*cutResult, error) {
	if cutRange == nil {
		return &cutResult{posterMediaPath: sourcePath}, nil
	}
	info, err := os.Stat(sourcePath)
	if err != nil {
		return nil, fmt.Errorf("source size: %w", err)
	}
	cut, err := q.tools.EncodeExactCut(ctx, media.CutOptions{
		SourcePath:       sourcePath,
		OutDir:           filepath.Join(w.workDir, "cut"),
		Settings:         settings,
		SourceWidth:      probe.Width,
		SourceHeight:     probe.Height,
		SourceFPS:        probe.FPS,
		SourceKbps:       int(info.Size() * 8 / max(1, probe.DurationMs)),
		SourceHDR:        probe.HDR,
		StartMs:          cutRange.startMs,
		EndMs:            cutRange.endMs,
		OnHardwareFailed: onHardwareFailed,
	})
	if err != nil {
		return nil, err
	}
	key := storage.RunScopedCutKey(claim.ID, claim.RunID)
	if _, err := w.upload(ctx, cut.Path, key); err != nil {
		return nil, err
	}
	return &cutResult{
		key:        &key,
		durationMs: new(cut.DurationMs),
		// Probe-derived; nil when the codec string could not be built.
		codecs:          db.NullIfEmpty(cut.Codecs),
		posterMediaPath: cut.Path,
	}, nil
}

// encodeAndUploadRenditions encodes the steps of the ladder that are not in
// encoded yet from the original source and uploads each rendition under a
// run-scoped key. The keys stay unpublished until the ready commit swaps the
// whole ladder in one transaction.
func (q *Queue) encodeAndUploadRenditions(ctx context.Context, claim *Claim, w *runWorkspace, sourcePath string, ladder []media.LadderStep, encoded map[string]renditionRecord, settings media.Settings, cutRange *trim, durationMs int64, hardwareFailed bool, progress *progressTracker) ([]renditionRecord, error) {
	var mediaTrim *media.Trim
	if cutRange != nil {
		mediaTrim = &media.Trim{StartMs: cutRange.startMs, EndMs: cutRange.endMs}
	}
	renditions := make([]renditionRecord, 0, len(ladder))
	missing, started := len(missingSteps(ladder, encoded)), 0
	for _, step := range ladder {
		if rendition, ok := encoded[step.Name]; ok {
			renditions = append(renditions, rendition)
			continue
		}
		if err := q.ensureStillPresent(ctx, claim); err != nil {
			return nil, err
		}
		started++
		cost := tierCost(step.Height, step.FPS)
		tier := &stageTier{Name: step.Name, Index: started, Count: missing}
		if err := abortUnless(q.commitStage(ctx, claim, "encoding", tier)); err != nil {
			return nil, err
		}
		encodeSettings := settings
		if hardwareFailed {
			encodeSettings.HardwareAcceleration = media.AccelNone
		}
		output, err := q.tools.EncodeRendition(ctx, media.EncodeOptions{
			SrcPath:          sourcePath,
			OutDir:           filepath.Join(w.workDir, "rendition-"+step.Name),
			Settings:         encodeSettings,
			Step:             step,
			DurationMs:       durationMs,
			Trim:             mediaTrim,
			OnProgress:       func(fraction float64) { progress.writeAt(cost, fraction) },
			OnHardwareFailed: func() { hardwareFailed = true },
		})
		if err != nil {
			return nil, err
		}
		key := storage.RunScopedRenditionKey(claim.ID, claim.RunID, step.Name)
		if _, err := w.upload(ctx, output.Path, key); err != nil {
			return nil, err
		}
		_ = os.Remove(output.Path)
		renditions = append(renditions, renditionRecord{
			Name:       step.Name,
			IsOG:       step.OG,
			Height:     output.Height,
			Width:      output.Width,
			FPS:        output.FPS,
			StorageKey: key,
			Codecs:     output.Codecs,
			SizeBytes:  output.SizeBytes,
		})
		progress.complete(cost)
	}
	return renditions, nil
}

// posterOutcome is how a best-effort poster grab went.
type posterOutcome int

const (
	posterNotTried posterOutcome = iota
	posterFound
	// posterPermanentEmpty: no candidate yields a frame.
	posterPermanentEmpty
	// posterTransientError: the grab failed for a reason unrelated to the
	// media.
	posterTransientError
)

func (q *Queue) extractPosterBestEffort(ctx context.Context, mediaPath, workDir string, durationMs int64) (posterOutcome, *media.Poster, error) {
	poster, err := q.tools.ExtractPoster(ctx, mediaPath, workDir, media.PosterOptions{DurationMs: durationMs})
	if err != nil {
		if ctx.Err() != nil {
			return posterNotTried, nil, err
		}
		q.log.Warn("poster extraction failed transiently", "path", mediaPath, "err", err)
		return posterTransientError, nil, nil
	}
	if poster == nil {
		return posterPermanentEmpty, nil, nil
	}
	return posterFound, poster, nil
}

// publishRunThumbnail publishes a poster under a run-scoped key.
func (q *Queue) publishRunThumbnail(ctx context.Context, claim *Claim, w *runWorkspace, poster *media.Poster) (*thumbPatch, error) {
	key := storage.RunScopedThumbKey(claim.ID, claim.RunID)
	if err := w.reserve(ctx, key); err != nil {
		return nil, err
	}
	if err := q.storage.PutClipThumbnail(ctx, q.tools, q.log, key, poster.JPEGPath); err != nil {
		return nil, err
	}
	return &thumbPatch{ThumbKey: &key, ThumbBlurHash: new(poster.BlurHash)}, nil
}
