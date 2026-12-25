package mediaqueue

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/elster-works/funkbild/server/internal/db"
	"github.com/elster-works/funkbild/server/internal/media"
	"github.com/elster-works/funkbild/server/internal/storage"
)

// runLadderUpdate brings a clip whose needed renditions are all encoded in
// line with the settings without touching its media: it drops the renditions
// the ladder no longer has, and renames the others where a dropped sibling
// changed their name.
func (q *Queue) runLadderUpdate(ctx context.Context, claim *Claim, settings media.Settings) error {
	ladder := claim.ladder(settings, *claim.Facts)
	encoded, err := q.encodedRenditions(ctx, claim, settings, *claim.Facts)
	if err != nil {
		return err
	}
	// The fingerprint promised a rendition the clip has lost.
	if len(encoded) < len(ladder) {
		return q.runMediaProcessing(ctx, claim, settings)
	}
	renditions := make([]renditionRecord, len(ladder))
	for i, step := range ladder {
		renditions[i] = encoded[step.Name]
	}
	if err := abortUnless(q.commitLadder(ctx, claim, claim.fingerprint(settings, *claim.Facts), renditions)); err != nil {
		return err
	}
	q.hub.PublishUpsert(ctx, claim.Row.AuthorID, claim.ID)
	return nil
}

// encodedRenditions returns the clip's stored renditions that fit a step of
// its ladder, by the step's name and labelled as the step asks.
func (q *Queue) encodedRenditions(ctx context.Context, claim *Claim, settings media.Settings, facts media.FingerprintFacts) (map[string]renditionRecord, error) {
	reusable := claim.reusable(settings, facts)
	if len(reusable) == 0 {
		return nil, nil
	}
	rows, err := db.Collect(ctx, q.pool, db.Scan(func(r *renditionRecord) []any {
		return []any{&r.Name, &r.Height, &r.Width, &r.FPS, &r.StorageKey, &r.Codecs, &r.SizeBytes}
	}), `select name, height, width, fps, storage_key, codecs, size_bytes from clip_rendition where clip_id = $1`, claim.ID)
	if err != nil {
		return nil, fmt.Errorf("read clip renditions: %w", err)
	}
	stored := make(map[string]renditionRecord, len(rows))
	for _, r := range rows {
		stored[r.Name] = r
	}
	encoded := map[string]renditionRecord{}
	for _, step := range claim.ladder(settings, facts) {
		if r, ok := stored[reusable[step.Name]]; ok {
			r.Name, r.IsOG = step.Name, step.OG
			encoded[step.Name] = r
		}
	}
	return encoded, nil
}

// missingSteps is the part of the ladder that still has to be encoded.
func missingSteps(ladder []media.LadderStep, encoded map[string]renditionRecord) []media.LadderStep {
	var missing []media.LadderStep
	for _, step := range ladder {
		if _, ok := encoded[step.Name]; !ok {
			missing = append(missing, step)
		}
	}
	return missing
}

// commitLadder settles the run with renditions as the clip's whole ladder.
// It reports false when the run lost the row.
func (q *Queue) commitLadder(ctx context.Context, claim *Claim, fingerprint string, renditions []renditionRecord) (bool, error) {
	var owned bool
	var intents []storage.DeletionInput
	err := db.Tx(ctx, q.pool, func(tx pgx.Tx) error {
		var u update
		u.set("encode_fingerprint", fingerprint)
		u.raw(`encode_failed_fingerprint = null, failure_reason = null`)
		u.finish(claim, false)
		var err error
		if owned, err = u.execOwned(ctx, tx, claim, "settle clip ladder"); err != nil || !owned {
			return err
		}
		previous, err := replaceRenditions(ctx, tx, claim.ID, renditions)
		if err != nil {
			return err
		}
		intents = storage.MediaAssetDeletionIntents(previous, renditionKeys(renditions), "rendition dropped from the ladder", runSource(claim.RunID))
		return storage.EnqueueDeletions(ctx, tx, intents)
	})
	if err != nil {
		return false, fmt.Errorf("commit clip ladder: %w", err)
	}
	if len(intents) > 0 {
		q.storage.Deletions.Wake()
	}
	return owned, nil
}
