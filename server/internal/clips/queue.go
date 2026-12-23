package clips

import (
	"context"
	"fmt"

	"github.com/elster-works/funkbild/server/internal/blurhash"
	"github.com/elster-works/funkbild/server/internal/db"
	"github.com/elster-works/funkbild/server/internal/httpx"
)

// queueRecentLimit is how many recent clips the queue snapshot lists besides
// active work.
const queueRecentLimit = 50

// queueActive holds for clips with work in flight: an upload that has not
// finished processing, or an encode queued or running.
const queueActive = `(c.status in ('pending', 'processing')
	or c.encode_request_id is not null or c.encode_run_id is not null)`

// queueVisible holds for clips the queue shows: not dismissed, or dismissed
// but still active. A dismissed clip comes back while it has work in
// flight.
const queueVisible = `(c.queue_dismissed_at is null or ` + queueActive + `)`

const queueColumns = `c.id, c.media_kind, c.title, c.privacy, c.status,
	(c.encode_request_id is not null or c.encode_run_id is not null),
	c.encode_progress, c.encode_stage, c.encode_tier, c.encode_tier_index, c.encode_tier_count,
	c.failure_reason, coalesce(c.thumb_key, case when c.status = 'pending' then
        (select 'preview:' || t.id::text from upload_ticket t where t.target_id = c.id
         and t.owner_id = c.author_id and t.preview_jpeg is not null limit 1) end), c.thumb_blur_hash, coalesce(c.cut_key, c.source_key),
	(select count(*)::int4 from clip_rendition r where r.clip_id = c.id),
	c.created_at, c.updated_at, c.game_id, g.slug`

func decodeQueueClip(r *rowReader) QueueClip {
	c := QueueClip{
		ID: r.uuid(), MediaKind: r.text(), Title: r.text(), Privacy: r.text(), Status: r.text(),
		EncodeActive: r.bool(), EncodeProgress: r.int4(), EncodeStage: r.textPtr(),
		EncodeTier: r.textPtr(), EncodeTierIndex: r.int4Ptr(), EncodeTierCount: r.int4Ptr(),
		FailureReason: r.textPtr(),
		ThumbVersion:  r.versionPtr(r.textBytes()), ThumbBlurHash: blurhash.Normalize(r.textPtr()),
		SourceVersion:  r.versionPtr(r.textBytes()),
		RenditionCount: r.int4(),
		CreatedAt:      httpx.Time(r.timestamptz()), UpdatedAt: httpx.Time(r.timestamptz()),
		GameID: r.uuidPtr(), GameSlug: r.textPtr(),
	}
	c.HasThumb = c.ThumbVersion != nil
	return c
}

// QueueSnapshot returns the queue a user sees when the stream opens or
// reconnects: every active clip (most recently updated first), then up to 50
// of the most recently created visible clips (newest first) without
// repeats. Active work is always included, even when it is older than the
// recent history. One statement, so both parts read one snapshot.
func QueueSnapshot(ctx context.Context, q db.Querier, authorID string) ([]QueueClip, error) {
	// Active rows count toward the 50 recent rows before they are dropped
	// from that part as repeats.
	out, err := db.Collect(ctx, q, readRows(0, decodeQueueClip), `
		select `+queueColumns+` from (
			select c.id, 0 as part from clip c
			where c.author_id = $1 and `+queueActive+`
			union all
			select recent.id, 1 from (
				select c.id, `+queueActive+` as active from clip c
				where c.author_id = $1 and `+queueVisible+`
				order by c.created_at desc
				limit `+fmt.Sprint(queueRecentLimit)+`
			) recent where not recent.active
		) q
		join clip c on c.id = q.id
		left join game g on g.id = c.game_id
		order by q.part,
			case when q.part = 0 then c.updated_at end desc,
			case when q.part = 1 then c.created_at end desc,
			c.id`, binaryResults, authorID)
	if err != nil {
		return nil, fmt.Errorf("queue snapshot: %w", err)
	}
	return out, nil
}

// QueueClipByID returns the clip as the queue shows it, or nil when the
// queue does not show it (missing, or dismissed and idle).
func QueueClipByID(ctx context.Context, q db.Querier, clipID string) (*QueueClip, error) {
	return loadByID(ctx, q, clipID, `select `+queueColumns+`
		from clip c left join game g on g.id = c.game_id
		where c.id = $1 and `+queueVisible, func(r *rowReader) *QueueClip {
		c := decodeQueueClip(r)
		return &c
	})
}

// requestPriority puts requests from an owner or admin waiting on the result
// ahead of background reconciliation (priority 90).
const requestPriority = 10

// MediaOptions controls how a request interacts with queued or running work.
type MediaOptions struct {
	Force       bool // Reprocess even when the committed media is current.
	RequireIdle bool // Skip clips with a pending request or a running lease.
}

// RequestMedia records work in the caller's transaction. Wake the worker after
// commit. It returns false for a missing clip, or a busy one with RequireIdle.
//
// A request made while a run holds the clip leaves that run's attempt count
// and progress alone; the run sees the new request id when it finishes and
// leaves the request queued. Otherwise queue state and progress reset
// together, so a ready clip never relies on a later progress reset that
// could race the worker's commit.
func RequestMedia(ctx context.Context, q db.Querier, clipID string, opts MediaOptions) (bool, error) {
	tag, err := q.Exec(ctx, `
		update clip set
			encode_request_id = gen_random_uuid(),
			encode_request_force = case when encode_request_id is null then $2 else encode_request_force or $2 end,
			encode_requested_at = coalesce(encode_requested_at, now()),
			encode_run_after = now(),
			encode_priority = case when encode_request_id is null then $3::int else least(encode_priority, $3::int) end,
			encode_claimed_request_id = case when encode_run_id is null then null else encode_claimed_request_id end,
			encode_attempt = case when encode_run_id is null then 0 else encode_attempt end,
			encode_progress = case when encode_run_id is null then 0 else encode_progress end,
			encode_stage = case when encode_run_id is null then null else encode_stage end,
			encode_tier = case when encode_run_id is null then null else encode_tier end,
			encode_tier_index = case when encode_run_id is null then null else encode_tier_index end,
			encode_tier_count = case when encode_run_id is null then null else encode_tier_count end,
			failure_reason = null,
			encode_failed_fingerprint = null,
			encode_failed_generation = null,
			updated_at = now()
		where id = $1 and (not $4::bool or (encode_request_id is null and encode_run_id is null))`,
		clipID, opts.Force, requestPriority, opts.RequireIdle)
	if err != nil {
		return false, fmt.Errorf("request clip media: %w", err)
	}
	return tag.RowsAffected() > 0, nil
}

// UploadPreview is called after PolicyOwnerAsset authorizes a pending clip.
func (s *Store) UploadPreview(ctx context.Context, clipID, ownerID string) (string, []byte, error) {
	var key string
	var jpeg []byte
	err := s.q.QueryRow(ctx, `select 'preview:' || id::text, preview_jpeg from upload_ticket
        where target_id = $1 and owner_id = $2 and preview_jpeg is not null limit 1`, clipID, ownerID).Scan(&key, &jpeg)
	if db.IsNoRows(err) {
		return "", nil, nil
	}
	return key, jpeg, err
}
