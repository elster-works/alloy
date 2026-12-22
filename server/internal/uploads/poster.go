package uploads

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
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

// SetPoster makes the frame on screen at timeMs (source time) the clip's
// thumbnail.
func (s *Service) SetPoster(ctx context.Context, clipID string, viewer *auth.User, timeMs int64) (*clips.Clip, error) {
	row, err := clips.LoadMutable(ctx, s.deps.Pool, clipID, viewer, clips.MutationRule{AllowAdmin: true, Statuses: []string{clips.StatusReady}})
	if err != nil {
		return nil, err
	}
	sourceKey, durationMs, err := row.VideoSource()
	if err != nil {
		return nil, err
	}

	// The frame must be one the published clip contains, so a trimmed clip's
	// comes from its committed cut.
	pick := media.FramePick{AtMs: min(max(timeMs, 0), durationMs)}
	if row.TrimStartMs != nil && row.TrimEndMs != nil {
		pick.Trim = &media.Trim{StartMs: *row.TrimStartMs, EndMs: *row.TrimEndMs}
	}
	var cutKey string
	if row.CutKey != nil {
		cutKey = *row.CutKey
	}

	// Identical requests share one grab. The key names the media and the
	// range, so a clip that changed never gets a frame of its old self.
	key := fmt.Sprintf("%s:%s:%s:%v:%d", clipID, sourceKey, cutKey, pick.Trim, pick.AtMs)
	poster, err := s.posterWork.Do(ctx, key, func(ctx context.Context) (*mediaEdit, error) {
		return s.grabPoster(ctx, sourceKey, cutKey, pick)
	})
	if errors.Is(err, media.ErrBusy) {
		busy := httpx.TooManyRequests(5)
		busy.Message = "Too many posters are being made"
		return nil, busy
	}
	if ctx.Err() != nil {
		// The client went away, so nothing reads this answer.
		return nil, httpx.BadRequest("The request was cancelled")
	}
	if err != nil || poster == nil {
		// A trim that finished meanwhile retired the cut under the grab.
		if replaced, checkErr := s.cutReplaced(ctx, row); checkErr != nil || replaced {
			return nil, cmp.Or[error](checkErr, clips.ProcessingConflict())
		}
		if err != nil {
			return nil, err
		}
		return nil, httpx.BadRequest("Could not extract a poster frame")
	}
	return s.publishEdit(ctx, row, *poster)
}

func (s *Service) cutReplaced(ctx context.Context, row *clips.Mutable) (bool, error) {
	var replaced bool
	err := s.deps.Pool.QueryRow(ctx,
		`select not exists (select 1 from clip where id = $1 and cut_key is not distinct from $2)`,
		row.ID, row.CutKey).Scan(&replaced)
	if err != nil {
		return false, fmt.Errorf("recheck clip cut: %w", err)
	}
	return replaced, nil
}

// grabPoster is the shared job: one frame grab from the committed media, read
// where it is stored rather than copied. It returns nil when there is no
// frame to grab.
func (s *Service) grabPoster(ctx context.Context, sourceKey, cutKey string, pick media.FramePick) (*mediaEdit, error) {
	var err error
	if pick.SourcePath, err = s.deps.Storage.Clips.LocalPath(sourceKey); err != nil {
		return nil, fmt.Errorf("poster source: %w", err)
	}
	if cutKey != "" {
		if pick.CutPath, err = s.deps.Storage.Clips.LocalPath(cutKey); err != nil {
			return nil, fmt.Errorf("poster cut: %w", err)
		}
	}
	frame, err := s.deps.Tools.PickFrame(ctx, pick)
	if err != nil || frame == nil {
		return nil, err
	}
	dir, err := s.deps.Storage.MakeMediaWorkDir("poster")
	if err != nil {
		return nil, err
	}
	poster, err := s.deps.Tools.ExtractPoster(ctx, frame.Path, dir, media.PosterOptions{At: &frame.At, Probe: frame.Probe})
	if err != nil || poster == nil {
		os.RemoveAll(dir) //nolint:errcheck
		return nil, err
	}
	time.AfterFunc(posterRetention, func() { os.RemoveAll(dir) }) //nolint:errcheck
	return &mediaEdit{jpegPath: poster.JPEGPath, blurHash: poster.BlurHash, timeMs: frame.SourceMs}, nil
}
