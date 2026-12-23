package media

import (
	"path/filepath"
	"testing"

	"github.com/elster-works/funkbild/server/internal/testutil"
)

func TestRotatedVideoKeepsItsDisplaySize(t *testing.T) {
	tools := testTools(t)
	ctx := t.Context()
	dir := t.TempDir()
	coded := filepath.Join(dir, "coded.mp4")
	generate(t, tools, "-f", "lavfi", "-i", "testsrc2=s=320x180:r=10:d=1.5", "-c:v", "libx264", "-pix_fmt", "yuv420p", coded)

	for _, tc := range []struct {
		rotation      string
		width, height int
	}{
		{"0", 320, 180}, {"90", 180, 320}, {"180", 320, 180}, {"270", 180, 320},
	} {
		t.Run(tc.rotation, func(t *testing.T) {
			dir := t.TempDir()
			src := filepath.Join(dir, "source.mp4")
			generate(t, tools, "-display_rotation:v:0", tc.rotation, "-i", coded, "-c", "copy", src)
			probe, err := tools.ProbeMedia(ctx, src)
			testutil.NoError(t, err)
			if probe.Width != tc.width || probe.Height != tc.height {
				t.Fatalf("probed %dx%d, want %dx%d", probe.Width, probe.Height, tc.width, tc.height)
			}

			cut, err := tools.EncodeExactCut(ctx, CutOptions{
				SourcePath: src, OutDir: filepath.Join(dir, "cut"), Settings: DefaultSettings(),
				SourceWidth: probe.Width, SourceHeight: probe.Height, SourceFPS: probe.FPS, EndMs: 1000,
			})
			testutil.NoError(t, err)
			if cut.Width != tc.width || cut.Height != tc.height {
				t.Errorf("cut %dx%d, want %dx%d", cut.Width, cut.Height, tc.width, tc.height)
			}

			// A tier fits by the displayed height, so the rotated clip has a
			// 240p rendition that its coded 180 lines would rule out.
			s := DefaultSettings()
			s.Tiers = []Tier{{Height: 240, MaxFPS: 10, MaxrateKbps: 500}, {Height: 144, MaxFPS: 10, MaxrateKbps: 300}}
			ladder := EffectiveLadder(s, probe.Height, probe.FPS)
			wantHeight, wantWidth := 144, 256
			if tc.height == 320 {
				wantHeight, wantWidth = 240, 136
			}
			if len(ladder) == 0 || ladder[0].Height != wantHeight {
				t.Fatalf("ladder %+v", ladder)
			}
			rendition, err := tools.EncodeRendition(ctx, EncodeOptions{
				SrcPath: src, OutDir: filepath.Join(dir, "rendition"), Settings: s, Step: ladder[0], DurationMs: probe.DurationMs,
			})
			testutil.NoError(t, err)
			if rendition.Width != wantWidth || rendition.Height != wantHeight {
				t.Errorf("rendition %dx%d, want %dx%d", rendition.Width, rendition.Height, wantWidth, wantHeight)
			}

			poster, err := tools.ExtractPoster(ctx, src, dir, PosterOptions{DurationMs: probe.DurationMs})
			if err != nil || poster == nil {
				t.Fatalf("poster %v %v", poster, err)
			}
			if _, w, h := probeImage(t, tools, poster.JPEGPath); w != tc.width || h != tc.height {
				t.Errorf("poster %dx%d, want %dx%d", w, h, tc.width, tc.height)
			}
		})
	}
}
