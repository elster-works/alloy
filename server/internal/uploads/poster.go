package uploads

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"time"

	"github.com/elster-works/funkbild/server/internal/auth"
	"github.com/elster-works/funkbild/server/internal/clips"
	"github.com/elster-works/funkbild/server/internal/httpx"
	"github.com/elster-works/funkbild/server/internal/media"
)

const (
	posterConcurrency = 2
	posterMaxWaiting  = 16
	// posterRetention is how long a finished grab's work directory stays
	// for the requests that shared it. They hardlink the JPEG into storage
	// the moment the grab finishes, so this is generous.
	posterRetention = time.Minute
)

// SetPoster extracts the frame at timeMs (source time) from the clip's
// stored source and makes it the clip's thumbnail.
func (s *Service) SetPoster(ctx context.Context, clipID string, viewer *auth.User, timeMs int64) (*clips.Clip, error) {
	row, err := clips.LoadMutable(ctx, s.deps.Pool, clipID, viewer, clips.MutationRule{AllowAdmin: true, Statuses: []string{clips.StatusReady}})
	if err != nil {
		return nil, err
	}
	sourceKey, durationMs, err := row.VideoSource()
	if err != nil {
		return nil, err
	}

	// Timestamps are source time; clamping into the committed trim range
	// keeps the poster on a frame the published clip actually contains.
	low, high := int64(0), durationMs
	if row.TrimStartMs != nil {
		low = *row.TrimStartMs
	}
	if row.TrimEndMs != nil {
		high = *row.TrimEndMs
	}
	timeMs = min(max(timeMs, low), high)

	// Identical requests share one grab. The key names the source, so a
	// clip whose media changed never gets a frame of the old file.
	key := clipID + ":" + sourceKey + ":" + strconv.FormatInt(timeMs, 10)
	poster, err := s.posterWork.Do(ctx, key, func(ctx context.Context) (*media.Poster, error) {
		return s.grabPoster(ctx, sourceKey, durationMs, timeMs)
	})
	if err != nil {
		if errors.Is(err, media.ErrBusy) {
			busy := httpx.TooManyRequests(5)
			busy.Message = "Too many posters are being made"
			return nil, busy
		}
		if ctx.Err() != nil {
			// The client went away, so nothing reads this answer.
			return nil, httpx.BadRequest("The request was cancelled")
		}
		return nil, err
	}
	if poster == nil {
		return nil, httpx.BadRequest("Could not extract a poster frame")
	}

	return s.publishEdit(ctx, row, mediaEdit{jpegPath: poster.JPEGPath, blurHash: poster.BlurHash, timeMs: timeMs})
}

// grabPoster is the shared job: one frame grab from the committed source,
// read where it is stored rather than copied.
func (s *Service) grabPoster(ctx context.Context, sourceKey string, durationMs, atMs int64) (*media.Poster, error) {
	sourcePath, err := s.deps.Storage.Clips.LocalPath(sourceKey)
	if err != nil {
		return nil, fmt.Errorf("poster source: %w", err)
	}
	dir, err := s.deps.Storage.MakeMediaWorkDir("poster")
	if err != nil {
		return nil, err
	}
	poster, err := s.deps.Tools.ExtractPoster(ctx, sourcePath, dir, media.PosterOptions{DurationMs: durationMs, AtMs: &atMs})
	if err != nil || poster == nil {
		os.RemoveAll(dir) //nolint:errcheck
		return nil, err
	}
	time.AfterFunc(posterRetention, func() { os.RemoveAll(dir) }) //nolint:errcheck
	return poster, nil
}
