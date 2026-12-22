package mediaqueue

import (
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/elster-works/funkbild/server/internal/clips"
	"github.com/elster-works/funkbild/server/internal/config"
	"github.com/elster-works/funkbild/server/internal/httpx"
	"github.com/elster-works/funkbild/server/internal/media"
	"github.com/elster-works/funkbild/server/internal/testutil"
)

func TestHDRTierReconciliation(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	q := f.newQueue(1)
	testutil.NoError(t, q.prepare(f.ctx))
	path := filepath.Join(t.TempDir(), "pq.mp4")
	testutil.NoError(t, f.tools.RunFFmpeg(f.ctx, media.FFmpegRun{Timeout: time.Minute, Args: []string{
		"-f", "lavfi", "-i", "testsrc2=s=256x144:r=10:d=1",
		"-vf", "format=yuv420p10le,setparams=color_trc=smpte2084:color_primaries=bt2020:colorspace=bt2020nc",
		"-c:v", "libx264", path,
	}}))
	hdr := f.insertClip(clipOptions{path: path})
	f.runNext(q, actionFull)
	sdr := f.insertClip(clipOptions{})
	f.runNext(q, actionFull)
	original := f.state(sdr)
	// Simulate pre-migration clips with no transfer information and matching SDR fingerprints.
	testutil.Exec(t, f.pool, `update clip set source_hdr=null,encode_fingerprint=$1 where id in ($2,$3)`, *original.EncodeFingerprint, hdr, sdr)
	q = f.newQueue(1)
	f.start(q)
	toggle := func(enabled bool, generation int) {
		tiers := f.config.Transcoding().Tiers
		tiers[0].HDR = enabled
		_, err := f.config.UpdateTranscoding(f.ctx, config.TranscodingRequest{
			Tiers: httpx.Optional[[]config.RenditionTier]{Set: true, Value: tiers},
		}, TranscodingHook)
		testutil.NoError(t, err)
		for _, id := range []string{hdr, sdr} {
			f.waitState(id, func(s clipState) bool {
				return s.EncodeGeneration == generation && s.EncodeRunID == nil && s.EncodeRequestID == nil
			})
		}
	}
	toggle(true, 2)
	c, err := clips.Load(f.ctx, f.pool, hdr)
	testutil.NoError(t, err)
	if !c.PlaybackHDR || len(c.Renditions) != 3 || c.Renditions[0].HDR || !c.Renditions[1].HDR || c.Renditions[1].FPS != 10 || c.Renditions[2].HDR {
		t.Fatalf("HDR playback %v, ladder %+v", c.PlaybackHDR, c.Renditions)
	}
	if !slices.Equal(original.RenditionKeys, f.state(sdr).RenditionKeys) {
		t.Error("SDR clip re-encoded")
	}
	toggle(false, 3)
	if got := f.state(hdr).Renditions; !slices.Equal(got, original.Renditions) {
		t.Errorf("after disabling HDR: %v", got)
	}
	if !slices.Equal(original.RenditionKeys, f.state(sdr).RenditionKeys) {
		t.Error("SDR clip re-encoded")
	}
}
