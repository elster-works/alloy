package media

import (
	"bytes"
	"context"
	"image/jpeg"
	"path/filepath"
	"testing"

	"github.com/elster-works/funkbild/server/internal/testutil"
)

func TestPosterToneMapping(t *testing.T) {
	tools := testTools(t)
	for _, tc := range []struct {
		transfer, primaries, matrix string
		minGray, maxGray            uint32
	}{
		{"smpte2084", "bt2020", "bt2020nc", 190, 245},
		{"arib-std-b67", "bt2020", "bt2020nc", 160, 245},
		{"bt709", "bt709", "bt709", 120, 132},
	} {
		t.Run(tc.transfer, func(t *testing.T) {
			dir := t.TempDir()
			src := filepath.Join(dir, "gray.mp4")
			generate(t, tools, "-f", "lavfi", "-i", "color=gray:s=64x64:d=1", "-c:v", "libx264",
				"-vf", "setparams=color_trc="+tc.transfer+":color_primaries="+tc.primaries+":colorspace="+tc.matrix, src)
			at := int64(0)
			poster, err := tools.ExtractPoster(context.Background(), src, dir, PosterOptions{DurationMs: 1000, AtMs: &at})
			testutil.NoError(t, err)
			if poster == nil {
				t.Fatal("missing poster")
			}
			img, err := jpeg.Decode(bytes.NewReader(readFile(t, poster.JPEGPath)))
			testutil.NoError(t, err)
			r, _, _, _ := img.At(32, 32).RGBA()
			if gray := r >> 8; gray < tc.minGray || gray > tc.maxGray {
				t.Errorf("poster gray = %d, want %d to %d", gray, tc.minGray, tc.maxGray)
			}
		})
	}
}
