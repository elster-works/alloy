package mediaqueue

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/elster-works/funkbild/server/internal/db"
	"github.com/elster-works/funkbild/server/internal/httpx"
	"github.com/elster-works/funkbild/server/internal/media"
)

// MediaRow is the media-bearing subset of a clip row a run reads, as it was
// when the run claimed it.
type MediaRow struct {
	AuthorID          string
	SourceKey         *string
	SourceHDR         *bool
	SourceContentType *string
	SourceAudioCodec  *string
	SourceSizeBytes   *int64
	SourceDurationMs  *int64
	WaveformKey       *string
	CutKey            *string
	ThumbKey          *string
	ThumbBlurHash     *string
	ThumbFailedAt     *time.Time
	ThumbTimeMs       *int64
	TrimStartMs       *int64
	TrimEndMs         *int64
	DurationMs        *int64
}

// Claim is one claimed run: the lease (RunID), the request it serves and the
// row as claimed.
type Claim struct {
	ID        string
	RunID     string
	RequestID string
	// Attempt counts the runs started for this request, this one included.
	Attempt                 int
	TargetGeneration        int
	Force                   bool
	DeferRenditions         bool
	Status                  string
	Row                     MediaRow
	EncodeFingerprint       *string
	EncodeFailedFingerprint *string
	EncodeFailedGeneration  *int
	// Facts is nil when the clip has no probed height or frame rate yet.
	Facts *media.FingerprintFacts
}

// staleLease is how old a lease's heartbeat may get before another run may
// take the clip over. Heartbeats come every 30 s.
const staleLeaseSQL = `interval '2 minutes'`

const leaseAvailableSQL = `c.encode_run_id is null or c.encode_locked_at is null
	or c.encode_locked_at < now() - ` + staleLeaseSQL

// Return the row under the claim's lock so that the run sees exactly what it claimed.
const claimReturningSQL = `
returning c.id, c.encode_request_id, c.encode_request_force, c.encode_attempt, c.status,
	c.author_id, c.source_key, c.source_content_type, c.source_audio_codec, c.source_size_bytes,
	c.source_duration_ms, c.waveform_key, c.cut_key, c.thumb_key, c.thumb_blur_hash, c.thumb_failed_at,
	c.thumb_time_ms, c.trim_start_ms, c.trim_end_ms, c.duration_ms, c.encode_fingerprint,
	c.encode_failed_fingerprint, c.encode_failed_generation, c.height, c.source_fps, c.source_hdr,
	c.defer_renditions and c.privacy = 'private' and c.trim_start_ms is null and c.trim_end_ms is null`

// The explicit claim takes the most urgent requested clip whose lease is
// free or stale. A claim of the request a previous run already held spends
// another attempt; a new request starts at one.
const claimExplicitSQL = `
with candidate as (
	select c.id
	from clip c
	where c.encode_request_id is not null
		and c.status in ('processing', 'ready')
		and not (c.id = any($2::uuid[]))
		and c.encode_run_after <= now()
		and (` + leaseAvailableSQL + `)
	order by
		c.encode_priority asc,
		c.encode_run_after asc,
		c.encode_requested_at asc,
		c.id asc
	limit 1
	for update skip locked
)
update clip c
set
	encode_run_id = $1::uuid,
	encode_locked_at = now(),
	encode_claimed_request_id = c.encode_request_id,
	encode_attempt = case
		when c.encode_claimed_request_id = c.encode_request_id
			then c.encode_attempt + 1
		else 1
	end,
	status = case when c.status = 'ready' then 'ready' else 'processing' end,
	failure_reason = null,
	updated_at = now()
from candidate
where c.id = candidate.id` + claimReturningSQL

// Reconciliation is split into three independently indexed probes (generation
// lag, missing thumbnail, and trim/cut mismatch) so idle sweeps stay O(1)
// index probes instead of scanning every ready clip with an OR predicate.
func claimReconciliationQuery(predicate string) string {
	return `
with candidate as (
	select c.id
	from clip c
	where c.status = 'ready' and c.media_kind = 'video'
		and c.source_key is not null
		and c.encode_request_id is null
		and not (c.id = any($4::uuid[]))
		and (` + leaseAvailableSQL + `)
		and c.encode_failed_generation is distinct from $3::int
		and (` + predicate + `)
	order by c.encode_generation asc, c.id asc
	limit 1
	for update skip locked
)
update clip c
set
	encode_request_id = $2::uuid,
	encode_request_force = false,
	encode_requested_at = now(),
	encode_run_after = now(),
	encode_priority = 90,
	encode_claimed_request_id = $2::uuid,
	encode_run_id = $1::uuid,
	encode_locked_at = now(),
	encode_attempt = 1,
	failure_reason = null,
	updated_at = now()
from candidate
where c.id = candidate.id` + claimReturningSQL
}

var claimReconciliationQueries = [3]string{
	// Generation lag (< or > lets B-tree range scan clip_encode_generation_claim_idx).
	claimReconciliationQuery(`c.encode_generation < $3::int or c.encode_generation > $3::int`),
	// Missing thumbnail (backed by clip_thumbnail_sweep_idx).
	claimReconciliationQuery(`c.thumb_key is null and c.thumb_failed_at is null`),
	// Trim/cut mismatch (backed by clip_trim_cut_mismatch_idx).
	claimReconciliationQuery(`(c.trim_start_ms is not null and c.trim_end_ms is not null) <> (c.cut_key is not null)`),
}

// claimClipMedia claims the next clip to process: an explicit request
// first, then reconciliation against generation. excluded clips (running
// here or held by WithClipMediaStopped) are skipped. It returns nil when
// nothing is due.
func claimClipMedia(ctx context.Context, q db.Querier, generation Generation, excluded []string) (*Claim, error) {
	if excluded == nil {
		excluded = []string{}
	}
	claim := &Claim{RunID: httpx.NewUUID(), TargetGeneration: generation.Generation}
	err := claim.scan(q.QueryRow(ctx, claimExplicitSQL, claim.RunID, excluded))
	if err == nil {
		return claim, nil
	}
	if !db.IsNoRows(err) {
		return nil, fmt.Errorf("claim clip media: %w", err)
	}
	for _, query := range claimReconciliationQueries {
		err = claim.scan(q.QueryRow(ctx, query, claim.RunID, httpx.NewUUID(), generation.Generation, excluded))
		if err == nil {
			return claim, nil
		}
		if !db.IsNoRows(err) {
			return nil, fmt.Errorf("claim clip media reconciliation: %w", err)
		}
	}
	return nil, nil
}

func (c *Claim) scan(row pgx.Row) error {
	r := &c.Row
	var height, sourceFPS *int
	err := row.Scan(
		&c.ID, &c.RequestID, &c.Force, &c.Attempt, &c.Status,
		&r.AuthorID, &r.SourceKey, &r.SourceContentType, &r.SourceAudioCodec, &r.SourceSizeBytes,
		&r.SourceDurationMs, &r.WaveformKey, &r.CutKey, &r.ThumbKey, &r.ThumbBlurHash, &r.ThumbFailedAt,
		&r.ThumbTimeMs, &r.TrimStartMs, &r.TrimEndMs, &r.DurationMs, &c.EncodeFingerprint,
		&c.EncodeFailedFingerprint, &c.EncodeFailedGeneration, &height, &sourceFPS, &r.SourceHDR, &c.DeferRenditions)
	if err == nil && height != nil && sourceFPS != nil {
		c.Facts = &media.FingerprintFacts{
			Height: *height, SourceFPS: *sourceFPS, SourceHDR: r.SourceHDR != nil && *r.SourceHDR, TrimStartMs: r.TrimStartMs, TrimEndMs: r.TrimEndMs,
		}
	}
	return err
}

// nextClipMediaRunAt is when the earliest pending request becomes claimable,
// counting a held lease as busy until it goes stale. Zero means none.
func nextClipMediaRunAt(ctx context.Context, q db.Querier, excluded []string) (time.Time, error) {
	if excluded == nil {
		excluded = []string{}
	}
	var next *time.Time
	err := q.QueryRow(ctx, `
		select min(
			case
				when `+leaseAvailableSQL+`
					then coalesce(c.encode_run_after, now())
				else greatest(
					coalesce(c.encode_run_after, now()),
					c.encode_locked_at + `+staleLeaseSQL+`
				)
			end
		) as next_run_at
		from clip c
		where c.encode_request_id is not null
			and c.status in ('processing', 'ready')
			and not (c.id = any($1::uuid[]))`, excluded).Scan(&next)
	if err != nil {
		return time.Time{}, fmt.Errorf("next clip media run: %w", err)
	}
	if next == nil {
		return time.Time{}, nil
	}
	return *next, nil
}
