package media

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/elster-works/funkbild/server/internal/testutil"
)

func TestHDRLadder(t *testing.T) {
	s := DefaultSettings()
	facts := FingerprintFacts{Height: 1080, SourceFPS: 30}
	sdr := EncodeFingerprint(s, facts)
	hdrFacts := facts
	hdrFacts.SourceHDR = true
	before := EncodeFingerprint(s, hdrFacts)
	s.Tiers[0].HDR = true
	if EncodeFingerprint(s, facts) != sdr || EncodeFingerprint(s, hdrFacts) == before {
		t.Fatal("only HDR source fingerprints should change")
	}
	steps := ExpectedLadder(s, hdrFacts)
	if len(steps) != 4 || steps[3].Name != "1080p30-hevc-hdr" || steps[3].Codec != CodecHEVC || !steps[3].HDR || steps[3].OG || steps[3].ToneMap {
		t.Fatalf("ladder %+v", steps)
	}
	for _, step := range steps[:3] {
		if !step.ToneMap || step.HDR {
			t.Fatalf("missing SDR fallback %+v", step)
		}
	}
	// The 30 fps source collapses both HEVC companions into one.
	s.Tiers = append(s.Tiers, Tier{Height: 1080, MaxFPS: 30, MaxrateKbps: 9000, Codec: CodecHEVC, HDR: true})
	steps = ExpectedLadder(s, hdrFacts)
	if len(steps) != 5 || steps[4].Tier.MaxrateKbps != 9000 || !steps[4].HDR {
		t.Fatalf("duplicate companions %+v", steps)
	}
}

func TestHDRVideo(t *testing.T) {
	tools := testTools(t)
	for _, tc := range []struct {
		transfer string
		codec    Codec
		prefix   string
	}{
		{"smpte2084", CodecH264, "hvc1.2.4."}, {"arib-std-b67", CodecAV1, "av01."},
	} {
		t.Run(tc.transfer, func(t *testing.T) {
			dir := t.TempDir()
			src := filepath.Join(dir, "source.mp4")
			generate(t, tools, "-f", "lavfi", "-i", "testsrc2=s=320x180:r=10:d=1", "-vf", "format=yuv420p10le,setparams=color_trc="+tc.transfer+":color_primaries=bt2020:colorspace=bt2020nc", "-c:v", "libx264", src)
			probe, err := tools.ProbeMedia(t.Context(), src)
			testutil.NoError(t, err)
			s := DefaultSettings()
			s.Tiers = []Tier{{Height: 144, MaxFPS: 10, MaxrateKbps: 500, Codec: tc.codec, HDR: true}}
			steps := ExpectedLadder(s, FingerprintFacts{Height: probe.Height, SourceFPS: 10, SourceHDR: probe.HDR})
			if len(steps) != 2 {
				t.Fatalf("steps %+v", steps)
			}
			check := func(path, transfer, format string) {
				out, err := tools.Probe(t.Context(), path)
				testutil.NoError(t, err)
				if v := out.Streams[0]; v.ColorTransfer != transfer || v.PixFmt != format {
					t.Errorf("%s: %+v", path, v)
				}
			}
			for _, step := range steps {
				out, err := tools.EncodeRendition(t.Context(), EncodeOptions{Settings: s, SrcPath: src, OutDir: filepath.Join(dir, step.Name), Step: step, DurationMs: 600, Trim: &Trim{StartMs: 200, EndMs: 800}})
				testutil.NoError(t, err)
				if out.DurationMs != 600 {
					t.Errorf("duration %d", out.DurationMs)
				}
				if step.HDR {
					check(out.Path, tc.transfer, "yuv420p10le")
					if !strings.HasPrefix(out.Codecs, tc.prefix) {
						t.Errorf("codecs %s", out.Codecs)
					}
				} else {
					check(out.Path, "bt709", "yuv420p")
				}
			}
			cut, err := tools.EncodeExactCut(t.Context(), CutOptions{SourcePath: src, Settings: s, SourceWidth: 320, SourceHeight: 180, SourceFPS: probe.FPS, SourceHDR: probe.HDR, StartMs: 200, EndMs: 800, OutDir: filepath.Join(dir, "cut")})
			testutil.NoError(t, err)
			check(cut.Path, "bt709", "yuv420p")
		})
	}
}
