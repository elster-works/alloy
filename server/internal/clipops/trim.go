package clipops

import (
	"context"
	"fmt"
	"math"

	"github.com/jackc/pgx/v5"

	"github.com/elster-works/funkbild/server/internal/auth"
	"github.com/elster-works/funkbild/server/internal/clips"
	"github.com/elster-works/funkbild/server/internal/db"
	"github.com/elster-works/funkbild/server/internal/httpx"
	"github.com/elster-works/funkbild/server/internal/storage"
)

// TrimRequest is the TrimClipRequest body. The numbers are decoded as
// float64 so a fraction is reported as a validation issue, not a decode
// error.
type TrimRequest struct {
	StartMs *float64 `json:"startMs"`
	EndMs   *float64 `json:"endMs"`
}

// maxSafeInteger is JavaScript's Number.MAX_SAFE_INTEGER, the bound on the
// integer fields.
const maxSafeInteger = 1<<53 - 1

// validate applies the TrimBody rules: integer startMs >= 0, integer
// endMs >= 1, and endMs - startMs >= clips.TrimMinRangeMs.
func (req *TrimRequest) validate() (startMs, endMs int64, err error) {
	v := httpx.NewValidator("request body")
	integer := func(value *float64, path string, min float64) (int64, bool) {
		switch {
		case value == nil:
			v.Add(path, "Required")
		case *value != math.Trunc(*value) || math.Abs(*value) > maxSafeInteger:
			v.Add(path, "Expected an integer")
		case *value < min:
			v.Add(path, fmt.Sprintf("Must be at least %v", min))
		default:
			return int64(*value), true
		}
		return 0, false
	}
	start, okStart := integer(req.StartMs, "startMs", 0)
	end, okEnd := integer(req.EndMs, "endMs", 1)
	if okStart && okEnd {
		v.Check(end-start >= clips.TrimMinRangeMs, "endMs", "The trimmed range is too short")
	}
	return start, end, v.Err()
}

// Trim sets a ready video's kept range and queues the media run that cuts
// it. Only the author may trim. It returns the clip, now processing.
func (s *Service) Trim(ctx context.Context, viewer *auth.User, clipID string, req TrimRequest) (*clips.Clip, error) {
	startMs, endMs, err := req.validate()
	if err != nil {
		return nil, err
	}
	row, err := clips.LoadMutable(ctx, s.Pool, clipID, viewer, clips.MutationRule{Statuses: []string{clips.StatusReady}})
	if err != nil {
		return nil, err
	}
	sourceKey, durationMs, err := row.VideoSource()
	if err != nil {
		return nil, err
	}

	resolved := clips.ResolveTrimRange(startMs, endMs, durationMs)
	if resolved.Kind == clips.TrimInvalid {
		return nil, httpx.BadRequest(resolved.Reason)
	}
	// A full-range request clears an existing trim; without one to clear
	// there is nothing to do.
	if resolved.Kind == clips.TrimFull && row.TrimStartMs == nil && row.TrimEndMs == nil && row.CutKey == nil {
		return nil, httpx.BadRequest("The trim covers the whole clip")
	}
	partial := resolved.Kind == clips.TrimPartial
	// A stale client must not turn an unchanged edit point into a full
	// re-encode; re-encoding is its own explicit action.
	if partial && row.CutKey != nil && row.TrimStartMs != nil && row.TrimEndMs != nil &&
		*row.TrimStartMs == resolved.StartMs && *row.TrimEndMs == resolved.EndMs {
		return nil, httpx.BadRequest("The trim is unchanged")
	}
	var trimStart, trimEnd *int64
	if partial {
		trimStart, trimEnd = &resolved.StartMs, &resolved.EndMs
	}

	queued, err := db.TxValue(ctx, s.Pool, func(tx pgx.Tx) (int, error) {
		// Locked as the poster route locks it, so a poster picked meanwhile
		// is either seen here or rejected once the clip is processing.
		var thumbKey *string
		var thumbTimeMs *int32
		err := tx.QueryRow(ctx, `select thumb_key, thumb_time_ms from clip where id = $1 for update`, clipID).
			Scan(&thumbKey, &thumbTimeMs)
		if db.IsNoRows(err) {
			return 0, clips.ProcessingConflict()
		}
		if err != nil {
			return 0, fmt.Errorf("lock clip poster: %w", err)
		}
		// The new cut gets an automatic poster of its own. A picked poster
		// stays while the cut still shows its frame; any other poster may
		// show footage the owner just cut, so it goes with this trim.
		staleThumb := ""
		if thumbKey != nil && (thumbTimeMs == nil ||
			!clips.TrimShowsFrame(partial, resolved.StartMs, resolved.EndMs, int64(*thumbTimeMs), durationMs)) {
			staleThumb = *thumbKey
		}

		// The status flip guards against other mutations; the null run id
		// also excludes a first-ingest run that is already ready but still
		// encoding its ladder, whose commit would clobber this trim.
		tag, err := tx.Exec(ctx, `
			update clip set trim_start_ms = $4, trim_end_ms = $5, status = 'processing', defer_renditions = false,
				thumb_key = case when $6 then null else thumb_key end,
				thumb_blur_hash = case when $6 then null else thumb_blur_hash end,
				thumb_time_ms = case when $6 then null else thumb_time_ms end,
				updated_at = now()
			where id = $1 and author_id = $2 and source_key = $3 and status = 'ready'
				and encode_run_id is null`,
			clipID, row.AuthorID, sourceKey, trimStart, trimEnd, staleThumb != "")
		if err != nil {
			return 0, fmt.Errorf("trim clip: %w", err)
		}
		if tag.RowsAffected() == 0 {
			return 0, clips.ProcessingConflict()
		}

		// The accepted trim makes every rendition stale, so their rows go
		// before playback can pick them, with durable deletion intents for
		// their objects in the same transaction. The committed cut keeps
		// cut_key until the run swaps in the new one.
		keys, err := deleteRenditions(ctx, tx, clipID)
		if err != nil {
			return 0, err
		}
		keys = append(keys, staleThumb)
		intents := storage.MediaAssetDeletionIntents(keys, nil, "trim invalidated derived media",
			storage.DeletionSource{Type: "clip-trim", ID: clipID})
		if err := storage.EnqueueDeletions(ctx, tx, intents); err != nil {
			return 0, err
		}
		if _, err := clips.RequestMedia(ctx, tx, clipID, clips.MediaOptions{}); err != nil {
			return 0, err
		}
		return len(intents), nil
	})
	if err != nil {
		return nil, err
	}
	if queued > 0 {
		s.Storage.Deletions.Wake()
	}
	s.Media.Wake()
	return s.updatedClip(ctx, row.AuthorID, clipID)
}

// deleteRenditions removes a clip's rendition rows and returns their
// storage keys.
func deleteRenditions(ctx context.Context, tx pgx.Tx, clipID string) ([]string, error) {
	keys, err := db.Collect(ctx, tx, pgx.RowTo[string],
		`delete from clip_rendition where clip_id = $1 returning storage_key`, clipID)
	if err != nil {
		return nil, fmt.Errorf("delete renditions: %w", err)
	}
	return keys, nil
}
