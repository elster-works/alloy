package mediaqueue

import (
	"testing"

	"github.com/elster-works/funkbild/server/internal/clipops"
	"github.com/elster-works/funkbild/server/internal/clipops/clipopstest"
	"github.com/elster-works/funkbild/server/internal/clips"
	"github.com/elster-works/funkbild/server/internal/httpx"
	"github.com/elster-works/funkbild/server/internal/testutil"
)

func TestDeferredDraft(t *testing.T) {
	for _, trigger := range []string{"unlisted", "public during ingest", "trim"} {
		t.Run(trigger, func(t *testing.T) {
			f := newFixture(t)
			q := f.newQueue(1)
			testutil.NoError(t, q.prepare(f.ctx))
			publisher := &clipopstest.Webhooks{}
			q.webhooks = publisher
			ops := clipops.Service{Pool: f.pool, Hub: f.hub, Storage: f.storage, Media: q, Webhooks: &clipopstest.Webhooks{}}
			id := f.insertClip(clipOptions{})
			_, err := f.pool.Exec(f.ctx, `update clip set privacy = 'private', defer_renditions = true where id = $1`, id)
			testutil.NoError(t, err)
			share := func(privacy string) {
				t.Helper()
				_, err := ops.Update(f.ctx, &f.user, id, clips.MetadataInput{Privacy: httpx.Optional[string]{Set: true, Value: privacy}})
				testutil.NoError(t, err)
			}
			if trigger == "public during ingest" {
				claim, err := claimClipMedia(f.ctx, f.pool, q.snap.generation, nil)
				testutil.NoError(t, err)
				if claim == nil || !claim.DeferRenditions {
					t.Fatal("expected source-only claim")
				}
				share(clips.PrivacyPublic)
				testutil.NoError(t, q.runMediaProcessing(f.ctx, claim, q.snap.settings))
			} else {
				f.runNext(q, actionFull)
			}
			draft := f.state(id)
			if draft.Status != "ready" || draft.SourceKey == nil || draft.ThumbKey == nil || draft.WaveformKey == nil ||
				draft.EncodeProgress != 100 || draft.EncodeRunID != nil || len(draft.Renditions) != 0 || draft.UploadTicketsCount != 0 ||
				deref(draft.Height) != 144 || deref(draft.SourceFPS) != 10 || deref(draft.DurationMs) < 1400 {
				t.Fatalf("draft = %+v", draft)
			}
			if claims, _ := publisher.Snapshot(); len(claims) != 0 {
				t.Fatal("source-only commit attempted an announcement")
			}
			switch trigger {
			case "unlisted":
				if draft.EncodeRequestID != nil {
					t.Fatal("unexpected draft request")
				}
				q.snap.generation.Generation++
				q.snap.settings.AudioBitrateKbps++
				f.runNext(q, actionSkip)
				f.runNext(q, noClaim)
				share(clips.PrivacyUnlisted)
				request := deref(f.state(id).EncodeRequestID)
				share(clips.PrivacyUnlisted)
				if request == "" || deref(f.state(id).EncodeRequestID) != request {
					t.Fatal("repeated share changed request")
				}
			case "public during ingest":
				if draft.PublishedAt == nil || draft.EncodeRequestID == nil {
					t.Fatal("publication lost during ingest")
				}
			case "trim":
				_, err := ops.Trim(f.ctx, &f.user, id, clipops.TrimRequest{StartMs: new(100.0), EndMs: new(1200.0)})
				testutil.NoError(t, err)
			}
			f.runNext(q, actionFull)
			if claims, _ := publisher.Snapshot(); len(claims) != 1 || claims[0].ClipID != id || !claims[0].InTx {
				t.Fatalf("first full encode announcement checks = %+v", claims)
			}
			done := f.state(id)
			if done.Status != "ready" || len(done.Renditions) != 2 || (done.CutKey != nil) != (trigger == "trim") ||
				deref(done.SourceKey) != *draft.SourceKey || deref(done.WaveformKey) != *draft.WaveformKey {
				t.Fatalf("after %s = %+v", trigger, done)
			}
			f.runNext(q, noClaim)
		})
	}
}
