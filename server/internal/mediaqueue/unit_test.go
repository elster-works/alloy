package mediaqueue

import (
	"context"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/elster-works/funkbild/server/internal/media"
	"github.com/elster-works/funkbild/server/internal/testutil"
)

func mustTx(t *testing.T, f *fixture) pgx.Tx {
	t.Helper()
	tx, err := f.pool.Begin(context.Background())
	testutil.NoError(t, err)
	t.Cleanup(func() { _ = tx.Rollback(context.Background()) })
	return tx
}

func TestChooseAction(t *testing.T) {
	settings := media.DefaultSettings()
	facts := &media.FingerprintFacts{Height: 1080, SourceFPS: 60}
	fp := media.EncodeFingerprint(settings, *facts)
	one, two := 1, 2
	trim := int64(10)
	trimmed := &media.FingerprintFacts{Height: 1080, SourceFPS: 60, TrimStartMs: &trim, TrimEndMs: &trim}
	trimmedFP := media.EncodeFingerprint(settings, *trimmed)
	type scenario struct {
		Claim
		snapshot
	}
	base := scenario{
		Claim:    Claim{Status: "ready", Facts: facts, EncodeFingerprint: &fp, Row: MediaRow{SourceKey: new("source"), ThumbKey: new("poster")}},
		snapshot: snapshot{settings: settings, generation: Generation{RetryFailuresGeneration: 1}},
	}
	cases := []struct {
		name string
		edit func(*scenario)
		want action
	}{
		{"current", func(*scenario) {}, actionSkip},
		{"screenshot", func(in *scenario) { in.Row.SourceContentType = new("image/webp") }, actionFull},
		{"forced", func(in *scenario) { in.Force = true }, actionFull},
		{"not ready", func(in *scenario) { in.Status = "processing" }, actionFull},
		{"no facts", func(in *scenario) { in.Facts = nil }, actionFull},
		{"stale fingerprint", func(in *scenario) { in.EncodeFingerprint = new("x") }, actionFull},
		{"other tier bitrate", func(in *scenario) {
			in.settings.Tiers = slices.Clone(in.settings.Tiers)
			in.settings.Tiers[1].MaxrateKbps++
		}, actionFull},
		{"tier dropped", func(in *scenario) { in.settings.Tiers = in.settings.Tiers[:1] }, actionLadder},
		{"tier dropped, forced", func(in *scenario) {
			in.settings.Tiers = in.settings.Tiers[:1]
			in.Force = true
		}, actionFull},
		{"tier dropped, cut missing", func(in *scenario) {
			in.settings.Tiers = in.settings.Tiers[:1]
			in.Facts = trimmed
			in.EncodeFingerprint = &trimmedFP
		}, actionFull},
		{"tier dropped, HDR unknown", func(in *scenario) {
			in.settings.Tiers = slices.Clone(in.settings.Tiers[:1])
			in.settings.Tiers[0].HDR = true
		}, actionProbeHDR},
		{"other link preview", func(in *scenario) {
			in.settings.Tiers = slices.Clone(in.settings.Tiers)
			in.settings.Tiers[0].OG, in.settings.Tiers[1].OG = false, true
		}, actionLadder},
		{"renditions no longer wanted", func(in *scenario) { in.DeferRenditions = true }, actionLadder},
		{"renditions wanted at last", func(in *scenario) { in.EncodeFingerprint = new(sourceOnlyFingerprint) }, actionFull},
		// Only what the ladder asks for counts, not what encodes it.
		{"other encoder", func(in *scenario) { in.settings.HardwareAcceleration = media.AccelQSV }, actionSkip},
		{"no fingerprint", func(in *scenario) { in.EncodeFingerprint = nil }, actionFull},
		{"failed this generation", func(in *scenario) {
			in.EncodeFingerprint = new("x")
			in.EncodeFailedFingerprint = &fp
			in.EncodeFailedGeneration = &one
		}, actionQuarantine},
		{"failed before the retry generation", func(in *scenario) {
			in.EncodeFingerprint = new("x")
			in.EncodeFailedFingerprint = &fp
			in.EncodeFailedGeneration = &one
			in.generation.RetryFailuresGeneration = 2
		}, actionFull},
		{"failed later generation", func(in *scenario) {
			in.EncodeFailedFingerprint = &fp
			in.EncodeFailedGeneration = &two
		}, actionQuarantine},
		{"cut missing", func(in *scenario) {
			in.Facts = trimmed
			in.EncodeFingerprint = &trimmedFP
		}, actionFull},
		{"cut stale", func(in *scenario) { in.Row.CutKey = new("cut") }, actionFull},
		{"thumbnail missing", func(in *scenario) { in.Row.ThumbKey = nil }, actionThumbnail},
		{"thumbnail failed", func(in *scenario) { in.Row.ThumbKey = nil; in.Row.ThumbFailedAt = new(time.Now()) }, actionSkip},
		{"no source", func(in *scenario) { in.Row.ThumbKey = nil; in.Row.SourceKey = nil }, actionSkip},
	}
	for _, tc := range cases {
		in := base
		tc.edit(&in)
		if got := actionFor(&in.Claim, &in.snapshot); got != tc.want {
			t.Errorf("%s: got %s, want %s", tc.name, got, tc.want)
		}
	}
}

func TestProgress(t *testing.T) {
	ladder := []media.LadderStep{{Height: 1080, FPS: 60}, {Height: 720, FPS: 30}}
	var got []int
	p := newProgressTracker(ladder, func(pct int) { got = append(got, pct) })
	p.complete(sourcePhaseCost)
	p.complete(posterPhaseCost)
	// The larger tier accounts for 75% of encoding. Clamp each fraction
	// to [0, 1] and leave the final percent for the ready commit.
	p.writeAt(1080*60, -1)
	p.writeAt(1080*60, 0.5)
	p.writeAt(1080*60, 2)
	p.complete(1080 * 60)
	p.complete(720 * 30)
	p.complete(finalizePhaseCost)
	if want := []int{0, 0, 0, 37, 75, 75, 99, 99}; !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}

	synctest.Test(t, func(t *testing.T) {
		var written []int
		w := &progressWriter{
			commit:      func(pct int) (bool, error) { written = append(written, pct); return true, nil },
			onCommitted: func(int) {},
			onError:     func(err error) { t.Fatal(err) },
		}
		w.write(5)
		time.Sleep(2*time.Second - time.Nanosecond)
		w.write(10)
		time.Sleep(time.Nanosecond)
		w.write(3) // cannot go backwards, even outside the throttle window
		w.write(50)
		w.write(99) // the last update bypasses the throttle, once
		w.write(99)
		if !slices.Equal(written, []int{5, 50, 99}) {
			t.Errorf("written = %v", written)
		}
	})
}

func TestParseGeneration(t *testing.T) {
	cases := map[string]bool{
		`{"generation":3,"signature":"abc","retryFailuresGeneration":2}`:   true,
		`{"generation":0,"signature":"abc","retryFailuresGeneration":0}`:   false,
		`{"generation":1.5,"signature":"abc","retryFailuresGeneration":0}`: false,
		`{"generation":1,"signature":"","retryFailuresGeneration":0}`:      false,
		`{"generation":1,"signature":"a"}`:                                 false,
		`{"generation":1,"signature":"a","retryFailuresGeneration":-1}`:    false,
		`"nope"`: false,
	}
	for raw, want := range cases {
		if _, ok := parseGeneration([]byte(raw)); ok != want {
			t.Errorf("%s: ok = %v", raw, ok)
		}
	}
}
