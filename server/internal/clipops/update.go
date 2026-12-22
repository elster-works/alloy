package clipops

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/elster-works/funkbild/server/internal/auth"
	"github.com/elster-works/funkbild/server/internal/clips"
	"github.com/elster-works/funkbild/server/internal/db"
	"github.com/elster-works/funkbild/server/internal/games"
	"github.com/elster-works/funkbild/server/internal/httpx"
)

// Update changes a clip's metadata as its author or an admin, in any
// status, and returns the clip. viewer is the session's active account.
func (s *Service) Update(ctx context.Context, viewer *auth.User, clipID string, req clips.MetadataInput) (*clips.Clip, error) {
	v := httpx.NewValidator("request body")
	u := req.Validate(v, false)
	if err := v.Err(); err != nil {
		return nil, err
	}
	row, err := clips.LoadMutable(ctx, s.Pool, clipID, viewer, clips.MutationRule{AllowAdmin: true})
	if err != nil {
		return nil, err
	}

	gameName, err := u.GameName(ctx, s.Games)
	if err != nil {
		return nil, err
	}

	// Stamp the first publication under the update's row lock: a processing
	// clip can become ready after loadMutable. Re-publishing keeps its place.
	var queued bool
	claimed, err := db.TxValue(ctx, s.Pool, func(tx pgx.Tx) (int, error) {
		tag, err := tx.Exec(ctx, `
			update clip set updated_at = now(),
				title = coalesce($2, title),
				description = case when $3 then $4 else description end,
				game_id = case when $5 then $6 else game_id end,
				game = case when $5 then $7 else game end,
				game_key = case when $5 then $9 else game_key end,
				privacy = coalesce($8, privacy),
				published_at = case when $8 = 'public' and status = 'ready'
					then coalesce(published_at, now()) else published_at end
			where id = $1`,
			clipID, u.Title, req.Description.Set, u.Description, req.GameID.Set, u.GameID, gameName, u.Privacy, games.NameKey(gameName))
		if err != nil {
			return 0, fmt.Errorf("update clip: %w", err)
		}
		if tag.RowsAffected() == 0 {
			return 0, httpx.NotFound()
		}
		if u.Privacy != nil && *u.Privacy != clips.PrivacyPrivate {
			// Consume the deferral once under the metadata update's lock.
			// Finalize will queue pending uploads. A running ingest needs a
			// new request ID so its source-only commit cannot settle this work.
			var needsRequest bool
			err := tx.QueryRow(ctx, `update clip set defer_renditions = false
				where id = $1 and defer_renditions
				returning status = 'ready' or encode_run_id is not null`, clipID).Scan(&needsRequest)
			if err != nil && !db.IsNoRows(err) {
				return 0, fmt.Errorf("release deferred renditions: %w", err)
			}
			if needsRequest {
				queued, err = clips.RequestMedia(ctx, tx, clipID, clips.MediaOptions{})
				if err != nil {
					return 0, err
				}
			}
		}
		if req.MentionedUserIDs.Set {
			if _, err := tx.Exec(ctx, `delete from clip_mention where clip_id = $1`, clipID); err != nil {
				return 0, fmt.Errorf("clear mentions: %w", err)
			}
		}
		if req.Tags.Set {
			if _, err := tx.Exec(ctx, `delete from clip_tag where clip_id = $1`, clipID); err != nil {
				return 0, fmt.Errorf("clear tags: %w", err)
			}
		}
		if err := u.InsertRelations(ctx, tx, clipID, row.AuthorID); err != nil {
			return 0, err
		}
		if u.Privacy == nil || *u.Privacy != clips.PrivacyPublic || row.Privacy == clips.PrivacyPublic {
			return 0, nil
		}
		return s.Webhooks.ClaimClipPublishedDeliveries(ctx, tx, clipID, "")
	})
	if err != nil {
		return nil, err
	}
	if queued {
		s.Media.Wake()
	}
	s.Webhooks.WakeClaimedClipPublishedDeliveries(claimed)
	return s.updatedClip(ctx, row.AuthorID, clipID)
}
