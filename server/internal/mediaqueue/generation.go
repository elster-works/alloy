package mediaqueue

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/elster-works/funkbild/server/internal/config"
	"github.com/elster-works/funkbild/server/internal/db"
	"github.com/elster-works/funkbild/server/internal/media"
)

// generationKey is the instance_setting row holding the encode generation.
const generationKey = "mediaEncodeGeneration"

// Generation is the media encode generation. It advances whenever the
// encoding-relevant settings change (their signature), and the reconciliation
// claim requeues every ready clip encoded under an older generation.
// RetryFailuresGeneration is the generation from which earlier quarantined
// failures are tried again: a settings change might fix them.
type Generation struct {
	Generation              int    `json:"generation"`
	Signature               string `json:"signature"`
	RetryFailuresGeneration int    `json:"retryFailuresGeneration"`
}

// parseGeneration validates the stored value: generation an integer >= 1, a
// non-empty signature, retryFailuresGeneration a non-negative integer.
func parseGeneration(raw []byte) (Generation, bool) {
	var stored struct {
		Generation              *json.Number `json:"generation"`
		Signature               *string      `json:"signature"`
		RetryFailuresGeneration *json.Number `json:"retryFailuresGeneration"`
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&stored); err != nil {
		return Generation{}, false
	}
	if stored.Generation == nil || stored.Signature == nil || stored.RetryFailuresGeneration == nil || *stored.Signature == "" {
		return Generation{}, false
	}
	generation, err := stored.Generation.Int64()
	if err != nil || generation < 1 {
		return Generation{}, false
	}
	retry, err := stored.RetryFailuresGeneration.Int64()
	if err != nil || retry < 0 {
		return Generation{}, false
	}
	return Generation{Generation: int(generation), Signature: *stored.Signature, RetryFailuresGeneration: int(retry)}, true
}

// SynchronizeMediaGeneration brings the stored generation in line with the
// transcoding settings t inside tx: a new signature advances the generation
// (and the failure-retry generation with it), an unreadable stored value is
// reset to generation 1. The row is locked for the rest of tx.
func SynchronizeMediaGeneration(ctx context.Context, tx pgx.Tx, t config.Transcoding) (Generation, error) {
	signature := t.MediaSignature()
	initial := Generation{Generation: 1, Signature: signature}
	initialJSON, _ := json.Marshal(initial)
	if _, err := tx.Exec(ctx, `
		insert into instance_setting (key, value, updated_at) values ($1, $2::jsonb, now())
		on conflict (key) do nothing`, generationKey, string(initialJSON)); err != nil {
		return Generation{}, fmt.Errorf("seed media generation: %w", err)
	}
	var raw []byte
	err := tx.QueryRow(ctx, `select value from instance_setting where key = $1 for update`, generationKey).Scan(&raw)
	if err != nil && !db.IsNoRows(err) {
		return Generation{}, fmt.Errorf("read media generation: %w", err)
	}
	current, ok := parseGeneration(raw)
	switch {
	case !ok:
		return initial, writeGeneration(ctx, tx, initial)
	case current.Signature != signature:
		next := current.Generation + 1
		current = Generation{Generation: next, Signature: signature, RetryFailuresGeneration: next}
		return current, writeGeneration(ctx, tx, current)
	}
	return current, nil
}

func writeGeneration(ctx context.Context, tx pgx.Tx, g Generation) error {
	value, _ := json.Marshal(g)
	if _, err := tx.Exec(ctx, `update instance_setting set value = $2::jsonb, updated_at = now() where key = $1`,
		generationKey, string(value)); err != nil {
		return fmt.Errorf("write media generation: %w", err)
	}
	return nil
}

// TranscodingHook has the shape of config.TranscodingHook: the admin
// transcoding save passes it so the generation advances in the same
// transaction as the settings, and new clips and the re-encode backlog follow
// the saved ladder atomically with the config. The queue picks the change up
// through its config subscription.
func TranscodingHook(ctx context.Context, tx pgx.Tx, next config.Transcoding) error {
	_, err := SynchronizeMediaGeneration(ctx, tx, next)
	return err
}

var _ config.TranscodingHook = TranscodingHook

// Settings converts the admin transcoding settings into the media package's
// encode settings.
func Settings(t config.Transcoding) media.Settings {
	s := media.Settings{
		VideoCodec:           media.Codec(t.VideoCodec),
		HardwareAcceleration: media.Acceleration(t.HardwareAcceleration),
		VAAPIDevice:          t.VAAPIDevice,
		Quality:              t.Quality,
		AudioBitrateKbps:     t.AudioBitrateKbps,
		Tiers:                make([]media.Tier, len(t.Tiers)),
	}
	for i, tier := range t.Tiers {
		s.Tiers[i] = media.Tier{
			Height:      tier.Height,
			MaxFPS:      tier.MaxFps,
			MaxrateKbps: tier.MaxrateKbps,
			Codec:       media.Codec(tier.Codec),
			OG:          tier.IsOG(),
			HDR:         tier.HDR,
		}
	}
	return s
}
