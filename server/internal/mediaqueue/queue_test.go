package mediaqueue

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/elster-works/funkbild/server/internal/clips"
	"github.com/elster-works/funkbild/server/internal/config"
	"github.com/elster-works/funkbild/server/internal/httpx"
	"github.com/elster-works/funkbild/server/internal/media"
	"github.com/elster-works/funkbild/server/internal/storage"
	"github.com/elster-works/funkbild/server/internal/testutil"
	"github.com/elster-works/funkbild/server/internal/uploads"
)

func TestVideoToReady(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	q := f.newQueue(1)
	f.start(q)
	id := f.insertClip(clipOptions{})
	q.Wake()

	s := f.waitIdle(id)
	if s.Status != "ready" || s.FailureReason != nil {
		t.Fatalf("status = %s, reason = %v", s.Status, deref(s.FailureReason))
	}
	if s.EncodeProgress != 100 || s.EncodeStage != nil || s.EncodeGeneration != 1 || s.EncodeFingerprint == nil {
		t.Fatalf("encode state = %+v", s)
	}
	if s.PublishedAt == nil {
		t.Error("public clip has no published_at")
	}
	if !hasPrefix(s.SourceKey, storage.RunScopedSourceKey(id, "")) || s.CutKey != nil {
		t.Errorf("source = %v cut = %v", deref(s.SourceKey), deref(s.CutKey))
	}
	if s.Width == nil || *s.Width != 256 || *s.Height != 144 || deref(s.SourceFPS) != 10 {
		t.Errorf("facts = %v x %v @ %v", deref(s.Width), deref(s.Height), deref(s.SourceFPS))
	}
	if d := deref(s.DurationMs); d < 1400 || d > 1600 {
		t.Errorf("duration = %d", d)
	}
	if !slices.Equal(s.Renditions, []string{"144p10", "144p5"}) {
		t.Errorf("renditions = %v", s.Renditions)
	}
	for _, key := range append([]string{deref(s.SourceKey), deref(s.WaveformKey)}, s.RenditionKeys...) {
		if !f.exists(f.storage.Clips, key) {
			t.Errorf("%s missing", key)
		}
	}
	if s.ThumbKey == nil || s.ThumbBlurHash == nil || !f.exists(f.storage.Thumbnails, *s.ThumbKey) {
		t.Fatalf("thumbnail = %v", deref(s.ThumbKey))
	}
	if !f.exists(f.storage.Thumbnails, media.ThumbnailVariantKey(*s.ThumbKey, 320)) {
		t.Error("thumbnail variant missing")
	}
	if s.UploadTicketsCount != 0 {
		t.Error("upload ticket survives the ready commit")
	}
	expected := media.EncodeFingerprint(Settings(f.config.Transcoding()), media.FingerprintFacts{Height: 144, SourceFPS: 10})
	if *s.EncodeFingerprint != expected {
		t.Errorf("fingerprint = %s, want %s", *s.EncodeFingerprint, expected)
	}

	// A ready clip whose media is current is settled without running the
	// pipeline.
	if ok, err := clips.RequestMedia(f.ctx, f.pool, id, clips.MediaOptions{}); err != nil || !ok {
		t.Fatal(ok, err)
	}
	q.Wake()
	again := f.waitIdle(id)
	if again.EncodeAttempt != 1 || !slices.Equal(again.RenditionKeys, s.RenditionKeys) || deref(again.ThumbKey) != *s.ThumbKey {
		t.Errorf("skip run changed media: %+v", again)
	}

	// Once due, the staged upload and nothing else goes.
	f.drainDeletions()
	files := f.storedFiles(id)
	for _, key := range append([]string{*s.SourceKey, *s.WaveformKey, *s.ThumbKey}, s.RenditionKeys...) {
		if !files[key] {
			t.Errorf("%s was deleted", key)
		}
	}
}

func TestScreenshot(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	q := f.newQueue(1)
	f.start(q)
	id := f.insertClip(clipOptions{kind: "image", contentType: "image/png", file: "shot.png"})
	q.Wake()

	s := f.waitIdle(id)
	if s.Status != "ready" || s.FailureReason != nil {
		t.Fatalf("status = %s, reason = %v", s.Status, deref(s.FailureReason))
	}
	if deref(s.SourceContentType) != "image/png" || deref(s.EncodeFingerprint) != screenshotFingerprint {
		t.Errorf("content type %v fingerprint %v", deref(s.SourceContentType), deref(s.EncodeFingerprint))
	}
	if deref(s.Width) != 96 || deref(s.Height) != 64 || len(s.Renditions) != 0 || s.DurationMs != nil {
		t.Errorf("screenshot row = %+v", s)
	}
	if !f.exists(f.storage.Clips, deref(s.SourceKey)) || !f.exists(f.storage.Thumbnails, deref(s.ThumbKey)) {
		t.Error("screenshot assets missing")
	}

	// Its author is over the quota now. Processing it again takes no more
	// space than it has, so that must not fail.
	testutil.Exec(t, f.pool, `update "user" set storage_quota_mode = 'limit', storage_quota_bytes = 1 where id = $1`, f.user.ID)
	_, err := clips.RequestMedia(f.ctx, f.pool, id, clips.MediaOptions{Force: true})
	testutil.NoError(t, err)
	q.Wake()
	if again := f.waitIdle(id); again.Status != "ready" || again.FailureReason != nil || deref(again.SourceKey) == deref(s.SourceKey) {
		t.Errorf("processed again: %+v, reason %q", again, deref(again.FailureReason))
	}
}

func TestTrim(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	q := f.newQueue(1)
	f.start(q)
	start, end := int64(300), int64(1200)
	id := f.insertClip(clipOptions{trimStart: &start, trimEnd: &end})
	q.Wake()

	s := f.waitIdle(id)
	if s.Status != "ready" || s.FailureReason != nil {
		t.Fatalf("status = %s, reason = %v", s.Status, deref(s.FailureReason))
	}
	if s.CutKey == nil || !f.exists(f.storage.Clips, *s.CutKey) {
		t.Fatalf("cut = %v", deref(s.CutKey))
	}
	if d := deref(s.DurationMs); d < 800 || d > 1000 {
		t.Errorf("cut duration = %d", d)
	}
	if !strings.Contains(deref(s.EncodeFingerprint), `"cut":[300,1200]`) {
		t.Errorf("fingerprint = %v", deref(s.EncodeFingerprint))
	}
	probe, err := f.tools.ProbeMedia(f.ctx, mustPath(t, f, s.RenditionKeys[0]))
	testutil.NoError(t, err)
	if probe.DurationMs > 1100 {
		t.Errorf("rendition is not cut: %d ms", probe.DurationMs)
	}
}

// A phone stores a portrait video as landscape frames and a rotation. Every
// size on the way to the player is that of the picture as shown.
func TestRotatedTrim(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	q := f.newQueue(1)
	f.start(q)
	src := filepath.Join(t.TempDir(), "rotated.mp4")
	out, err := exec.CommandContext(f.ctx, f.tools.FFmpeg, "-loglevel", "error", "-display_rotation:v:0", "90",
		"-i", filepath.Join(f.files, "video.mp4"), "-c", "copy", src).CombinedOutput()
	if err != nil {
		t.Fatalf("rotate: %v\n%s", err, out)
	}
	coded, err := f.tools.ProbeMedia(f.ctx, filepath.Join(f.files, "video.mp4"))
	testutil.NoError(t, err)
	width, height := coded.Height, coded.Width

	start, end := int64(300), int64(1400)
	id := f.insertClip(clipOptions{path: src, trimStart: &start, trimEnd: &end})
	q.Wake()
	s := f.waitIdle(id)
	if s.Status != "ready" || deref(s.Width) != width || deref(s.Height) != height {
		t.Fatalf("clip is %s, %dx%d, want %dx%d (%s)", s.Status, deref(s.Width), deref(s.Height), width, height, deref(s.FailureReason))
	}
	cut, err := f.tools.ProbeMedia(f.ctx, mustPath(t, f, deref(s.CutKey)))
	testutil.NoError(t, err)
	if cut.Width != width || cut.Height != height {
		t.Errorf("cut is %dx%d, want %dx%d", cut.Width, cut.Height, width, height)
	}
	for _, key := range s.RenditionKeys {
		rendition, err := f.tools.ProbeMedia(f.ctx, mustPath(t, f, key))
		testutil.NoError(t, err)
		if rendition.Width >= rendition.Height {
			t.Errorf("rendition is %dx%d", rendition.Width, rendition.Height)
		}
	}
}

func mustPath(t *testing.T, f *fixture, key string) string {
	t.Helper()
	path, err := f.storage.Clips.LocalPath(key)
	testutil.NoError(t, err)
	return path
}

func TestProbeFailureFailsAfterAttemptCap(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	q := f.newQueue(1)
	f.start(q)
	id := f.insertClip(clipOptions{file: "audio.mp4"})
	q.Wake()

	if s := f.runToFailure(q, id); deref(s.FailureReason) != "No video track found" {
		t.Fatalf("failure reason %q", deref(s.FailureReason))
	}
}

// ffmpeg quotes metadata of the file, which is text of any encoding. A reason
// that cannot be stored would leave the claim to expire and the run to repeat.
func TestBinaryFailureReasonIsStored(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	q := f.newQueue(1)
	testutil.NoError(t, q.prepare(f.ctx))
	id := f.insertClip(clipOptions{})
	claim := &Claim{ID: id}
	testutil.NoError(t, f.pool.QueryRow(f.ctx, `update clip set encode_run_id = gen_random_uuid(), encode_locked_at = now(),
  encode_claimed_request_id = encode_request_id, encode_attempt = $2 where id = $1
  returning encode_run_id::text, encode_request_id::text`, id, MaxAttempts).Scan(&claim.RunID, &claim.RequestID))

	outcome, err := q.failClipMedia(f.ctx, claim, "ffmpeg: \x00title \xe4\xf6"+strings.Repeat("ü", 600), nil, false)
	if err != nil || outcome != failFailed {
		t.Fatalf("outcome %v, %v", outcome, err)
	}
	want := "ffmpeg: title \uFFFD" + strings.Repeat("ü", failureReasonLimit-15)
	if s := f.state(id); s.Status != "failed" || deref(s.FailureReason) != want {
		t.Fatalf("clip %s: %q", s.Status, deref(s.FailureReason))
	}
}

func TestAbortDuringEncodeLeavesNoOrphans(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	q := f.newQueue(1)
	var (
		once       sync.Once
		stopped    = make(chan error, 1)
		duringStop clipState
		orphans    int
	)
	var id string
	q.onStage = func(ctx context.Context, clipID, stage string, tier *stageTier) {
		if stage != "encoding" || tier == nil || tier.Index != 2 {
			return
		}
		once.Do(func() {
			go func() {
				stopped <- q.WithClipMediaStopped(context.Background(), clipID, func() error {
					duringStop = f.state(clipID)
					// The first rendition was uploaded but never committed.
					return f.pool.QueryRow(f.ctx, `
						select count(*) from storage_deletion
						where source_type = 'media-run' and reason = 'failed media processing asset'
							and storage_key like '%/rendition-144p10-%'`).Scan(&orphans)
				})
			}()
			// Hold the run here until the cancellation reaches it, so the
			// first rendition is uploaded but never committed.
			select {
			case <-ctx.Done():
			case <-time.After(10 * time.Second):
				t.Error("run was not cancelled")
			}
		})
	}
	f.start(q)
	id = f.insertClip(clipOptions{})
	q.Wake()

	select {
	case err := <-stopped:
		testutil.NoError(t, err)
	case <-time.After(60 * time.Second):
		t.Fatal("WithClipMediaStopped did not return")
	}
	if duringStop.EncodeRunID != nil || deref(duringStop.FailureReason) != cancellationReason ||
		duringStop.EncodeRequestID == nil || duringStop.EncodeAttempt != 0 {
		t.Fatalf("state while stopped = %+v", duringStop)
	}
	if orphans != 1 {
		t.Fatalf("uncommitted rendition deletions queued = %d, want 1", orphans)
	}

	// The request survived the cancellation, so the clip finishes.
	s := f.waitIdle(id)
	if s.Status != "ready" {
		t.Fatalf("status = %s, reason = %v", s.Status, deref(s.FailureReason))
	}
	f.drainDeletions()
	want := map[string]bool{*s.SourceKey: true, *s.WaveformKey: true, *s.ThumbKey: true}
	for _, key := range s.RenditionKeys {
		want[key] = true
	}
	for _, key := range storage.ThumbnailVariantKeys(*s.ThumbKey) {
		want[key] = true
	}
	got := f.storedFiles(id)
	for key := range got {
		if !want[key] {
			t.Errorf("orphan %s", key)
		}
	}
	for key := range want {
		if !got[key] {
			t.Errorf("%s missing", key)
		}
	}
}

// A client that missed the first answer sends finalize again.
func TestRepeatedFinalizeLeavesTheEncodeRunning(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	q := f.newQueue(1)
	service := uploads.New(uploads.Options{Pool: f.pool, Storage: f.storage, Config: f.config, Tools: f.tools, Hub: f.hub, Media: q, Logger: quietLog()})
	var once sync.Once
	answer := make(chan error, 1)
	q.onStage = func(ctx context.Context, clipID, stage string, _ *stageTier) {
		if stage != "encoding" {
			return
		}
		once.Do(func() {
			go func() {
				_, err := service.Finalize(context.Background(), clipID, &f.user)
				answer <- err
			}()
			select {
			case err := <-answer:
				if apiErr, ok := httpx.AsError(err); !ok || apiErr.Code != "clip_state_conflict" {
					t.Errorf("repeated finalize = %v", err)
				}
			case <-ctx.Done():
				t.Error("repeated finalize cancelled the encode")
			case <-time.After(30 * time.Second):
				t.Error("repeated finalize did not answer")
			}
		})
	}
	f.start(q)
	id := f.insertClip(clipOptions{})
	q.Wake()
	if s := f.waitIdle(id); s.Status != "ready" {
		t.Fatalf("status = %s, reason = %v", s.Status, deref(s.FailureReason))
	}
}

func TestMediaLeaseTakeover(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	q := f.newQueue(1)
	testutil.NoError(t, q.prepare(f.ctx))
	id := f.insertClip(clipOptions{})
	testutil.Exec(t, f.pool, `update clip set encode_run_id = gen_random_uuid(), encode_locked_at = now(),
  encode_claimed_request_id = encode_request_id, encode_attempt = 1 where id = $1`, id)
	f.runNext(q, noClaim)
	next, err := nextClipMediaRunAt(f.ctx, f.pool, nil)
	if err != nil || time.Until(next) < 100*time.Second {
		t.Fatalf("next run at %v (%v), want when the lease goes stale", next, err)
	}
	testutil.Exec(t, f.pool, `update clip set encode_locked_at = now() - interval '3 minutes' where id = $1`, id)
	f.runNext(q, actionFull)
	s := f.state(id)
	if s.Status != "ready" || s.EncodeAttempt != 2 || s.EncodeRequestID != nil || s.EncodeRunID != nil {
		t.Fatalf("after takeover: %+v", s)
	}
}

func TestStartRecoversInterruptedRuns(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	id := f.insertClip(clipOptions{})
	// The previous process died during attempt 1.
	testutil.Exec(t, f.pool, `
		update clip set encode_run_id = gen_random_uuid(), encode_locked_at = now(), encode_stage = 'encoding',
			encode_claimed_request_id = encode_request_id, encode_attempt = 1
		where id = $1`, id)
	before := f.state(id)
	q := f.newQueue(1)
	f.start(q)
	s := f.state(id)
	if s.EncodeRunID != nil || s.EncodeStage != nil || deref(s.EncodeRequestID) != deref(before.EncodeRequestID) {
		t.Fatalf("recovered state = %+v", s)
	}
	if wait := time.Until(*s.EncodeRunAfter); wait < 25*time.Second || wait > 31*time.Second {
		t.Errorf("recovered run waits %v, want the attempt-1 backoff", wait)
	}
}

func TestTranscodingChangeBumpsGenerationAndRequeues(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	q := f.newQueue(1)
	f.start(q)
	id := f.insertClip(clipOptions{})
	q.Wake()
	first := f.waitIdle(id)
	if first.Status != "ready" || first.EncodeGeneration != 1 {
		t.Fatalf("first run: %+v", first)
	}

	tiers := []config.RenditionTier{{Height: 144, MaxFps: 10, MaxrateKbps: 250}}
	_, err := f.config.UpdateTranscoding(f.ctx, config.TranscodingRequest{
		Tiers: httpx.Optional[[]config.RenditionTier]{Set: true, Value: tiers},
	}, TranscodingHook)
	testutil.NoError(t, err)
	raw := testutil.Value[[]byte](t, f.pool, `select value from instance_setting where key = $1`, generationKey)
	g, ok := parseGeneration(raw)
	if !ok || g.Generation != 2 || g.RetryFailuresGeneration != 2 || g.Signature != f.config.Transcoding().MediaSignature() {
		t.Fatalf("generation = %+v (%s)", g, raw)
	}

	s := f.waitState(id, func(s clipState) bool {
		return s.EncodeGeneration == 2 && s.EncodeRunID == nil && s.EncodeRequestID == nil
	})
	if s.Status != "ready" || !slices.Equal(s.Renditions, []string{"144p"}) {
		t.Fatalf("after re-encode: %+v", s)
	}
	if *s.EncodeFingerprint == *first.EncodeFingerprint {
		t.Error("fingerprint did not change")
	}

	// The same settings again change nothing.
	again, err := SynchronizeMediaGeneration(f.ctx, mustTx(t, f), f.config.Transcoding())
	if err != nil || again.Generation != 2 {
		t.Fatalf("resync = %+v %v", again, err)
	}
}

func TestLadderChangeKeepsEncodedRenditions(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	q := f.newQueue(1)
	var mu sync.Mutex
	var stages []string
	q.onStage = func(_ context.Context, id, stage string, tier *stageTier) {
		if stage == "downloading" && f.state(id).EncodeProgress != 0 {
			t.Error("a new run starts with the progress of the last one")
		}
		mu.Lock()
		defer mu.Unlock()
		if tier != nil {
			stage = fmt.Sprintf("%s %d/%d", tier.Name, tier.Index, tier.Count)
		}
		stages = append(stages, stage)
	}
	f.start(q)
	id := f.insertClip(clipOptions{trimStart: new(int64(300)), trimEnd: new(int64(1200))})
	q.Wake()
	first := f.waitIdle(id)
	if !slices.Equal(first.Renditions, []string{"144p10", "144p5"}) {
		t.Fatalf("first run: %+v", first)
	}
	both := f.config.Transcoding().Tiers
	change := func(generation int, tiers ...config.RenditionTier) (clipState, []string) {
		t.Helper()
		mu.Lock()
		stages = nil
		mu.Unlock()
		_, err := f.config.UpdateTranscoding(f.ctx, config.TranscodingRequest{
			Tiers: httpx.Optional[[]config.RenditionTier]{Set: true, Value: tiers},
		}, TranscodingHook)
		testutil.NoError(t, err)
		s := f.waitState(id, func(s clipState) bool {
			return s.EncodeGeneration == generation && s.EncodeRunID == nil && s.EncodeRequestID == nil
		})
		mu.Lock()
		defer mu.Unlock()
		return s, slices.Clone(stages)
	}

	// The remaining tier keeps its file under its new name, and nothing runs.
	dropped, ran := change(2, both[0])
	if len(ran) != 0 || !slices.Equal(dropped.Renditions, []string{"144p"}) ||
		!slices.Equal(dropped.RenditionKeys, first.RenditionKeys[:1]) {
		t.Fatalf("after dropping a tier: ran %v, %+v", ran, dropped)
	}
	if deref(dropped.CutKey) != deref(first.CutKey) || deref(dropped.ThumbKey) != deref(first.ThumbKey) || dropped.EncodeProgress != 100 {
		t.Errorf("dropping a tier touched other media: %+v", dropped)
	}
	f.drainDeletions()
	if !f.exists(f.storage.Clips, first.RenditionKeys[0]) || f.exists(f.storage.Clips, first.RenditionKeys[1]) {
		t.Error("want the kept rendition's file, and only that")
	}

	// Only the tier that is new gets encoded.
	added, ran := change(3, both...)
	if !slices.Contains(ran, "144p5 1/1") || slices.ContainsFunc(ran, func(s string) bool { return strings.HasPrefix(s, "144p10") }) {
		t.Errorf("after adding a tier: ran %v", ran)
	}
	if !slices.Equal(added.Renditions, first.Renditions) || added.RenditionKeys[0] != first.RenditionKeys[0] ||
		added.RenditionKeys[1] == first.RenditionKeys[1] || deref(added.ThumbKey) != deref(first.ThumbKey) {
		t.Errorf("after adding a tier: %+v", added)
	}
	f.drainDeletions()
	for _, key := range added.RenditionKeys {
		if !f.exists(f.storage.Clips, key) {
			t.Errorf("rendition file %s is gone", key)
		}
	}

	// The link preview moves without an encode.
	both[1].OG = new(true)
	preview, ran := change(4, both...)
	if len(ran) != 0 || !slices.Equal(preview.RenditionKeys, added.RenditionKeys) {
		t.Errorf("after moving the link preview: ran %v, %+v", ran, preview)
	}
	if og := testutil.Value[string](t, f.pool, `select name from clip_rendition where clip_id = $1 and is_og`, id); og != "144p5" {
		t.Errorf("link preview rendition = %s", og)
	}
	// A rendition that went missing is encoded again, whatever the
	// fingerprint says.
	testutil.Exec(t, f.pool, `delete from clip_rendition where clip_id = $1 and name = '144p10'`, id)
	healed, ran := change(5, both[0])
	if !slices.Contains(ran, "144p 1/1") || !slices.Equal(healed.Renditions, []string{"144p"}) {
		t.Errorf("after losing a rendition: ran %v, %+v", ran, healed)
	}
}

func TestTwoWorkersNeverShareAClip(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	// Record leases in the claiming transaction, including any superseded
	// before the corresponding goroutine can start.
	testutil.Exec(t, f.pool, `
  create table claimed_run(clip_id uuid);
  create function record_claim() returns trigger language plpgsql as $$
  begin
   insert into claimed_run values (new.id);
   return new;
  end $$;
  create trigger record_claim after update of encode_run_id on clip for each row
   when (new.encode_run_id is not null and new.encode_run_id is distinct from old.encode_run_id)
   execute function record_claim()`)
	a, b := f.newQueue(2), f.newQueue(2)
	f.start(a)
	f.start(b)
	var ids []string
	for range 4 {
		ids = append(ids, f.insertClip(clipOptions{}))
	}
	a.Wake()
	b.Wake()
	for _, id := range ids {
		if s := f.waitIdle(id); s.Status != "ready" {
			t.Errorf("%s: %s %v", id, s.Status, deref(s.FailureReason))
		}
		if n := testutil.Value[int](t, f.pool, `select count(*) from claimed_run where clip_id = $1`, id); n != 1 {
			t.Errorf("clip %s claimed %d times", id, n)
		}
	}
}

func TestShutdownReleasesClaim(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	q := f.newQueue(1)
	reached := make(chan context.Context, 1)
	var once sync.Once
	q.onStage = func(ctx context.Context, clipID, stage string, tier *stageTier) {
		if stage == "encoding" {
			once.Do(func() { reached <- ctx })
			<-ctx.Done()
		}
	}
	testutil.NoError(t, q.Start(f.ctx))
	id := f.insertClip(clipOptions{})
	q.Wake()
	select {
	case ctx := <-reached:
		q.Stop()
		// A stopped worker must not see the released request as runnable.
		if _, err := nextClipMediaRunAt(ctx, f.pool, nil); !errors.Is(err, context.Canceled) {
			t.Fatalf("schedule after shutdown: %v", err)
		}
	case <-time.After(60 * time.Second):
		t.Fatal("run did not reach the ladder")
	}
	s := f.state(id)
	if s.EncodeRunID != nil || s.EncodeRequestID == nil || deref(s.FailureReason) != shutdownReason || s.EncodeAttempt != 0 {
		t.Fatalf("after shutdown: %+v", s)
	}
}

var _ uploads.MediaQueue = (*Queue)(nil)
