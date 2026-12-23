package media

import (
	"bytes"
	"context"
	"fmt"
	"image/jpeg"
	"math"
	"path/filepath"
	"slices"
	"testing"

	"github.com/elster-works/funkbild/server/internal/testutil"
)

// numberedVideo writes a video whose frames get brighter one by one, so a
// decoded picture names its frame. retime is a setpts expression.
func numberedVideo(t *testing.T, tools *Tools, path string, fps float64, frames int, retime string, output ...string) {
	t.Helper()
	filter := fmt.Sprintf("nullsrc=s=64x64:r=%v,trim=end_frame=%d,geq=lum='16+N*6':cb=128:cr=128", fps, frames)
	if retime != "" {
		filter += ",settb=1/90000,setpts='" + retime + "'"
	}
	args := []string{"-f", "lavfi", "-i", filter, "-fps_mode", "passthrough", "-enc_time_base", "1:90000",
		"-c:v", "libx264", "-preset", "ultrafast", "-bf", "2", "-crf", "8", "-pix_fmt", "yuv420p"}
	generate(t, tools, append(append(args, output...), path)...)
}

// frameNumber undoes numberedVideo's brightness, stretched to full range by
// the conversion to grey or RGB.
func frameNumber(level float64) int { return int(math.Round(level * 219 / 255 / 6)) }

// videoFrameNumbers decodes a numbered video and lists its frames.
func videoFrameNumbers(t *testing.T, tools *Tools, path string) []int {
	t.Helper()
	raw := filepath.Join(t.TempDir(), "frames.gray")
	generate(t, tools, "-i", path, "-fps_mode", "passthrough", "-f", "rawvideo", "-pix_fmt", "gray", raw)
	var numbers []int
	for frame := range slices.Chunk(readFile(t, raw), 64*64) {
		sum := 0
		for _, v := range frame {
			sum += int(v)
		}
		numbers = append(numbers, frameNumber(float64(sum)/float64(len(frame))))
	}
	return numbers
}

func posterFrameNumber(t *testing.T, tools *Tools, frame *PickedFrame) int {
	t.Helper()
	poster, err := tools.ExtractPoster(context.Background(), frame.Path, t.TempDir(), PosterOptions{At: &frame.At})
	testutil.NoError(t, err)
	if poster == nil {
		t.Fatalf("no poster for %+v", frame)
	}
	img, err := jpeg.Decode(bytes.NewReader(readFile(t, poster.JPEGPath)))
	testutil.NoError(t, err)
	r, _, _, _ := img.At(32, 32).RGBA()
	return frameNumber(float64(r >> 8))
}

// A cut to [0 s, 1 s) of a 30 fps video that turns white at 1 s is black
// throughout, and so is every poster picked from it.
func TestPickedPosterShowsAFrameOfTheCut(t *testing.T) {
	tools := testTools(t)
	dir := t.TempDir()
	ctx := context.Background()
	src := filepath.Join(dir, "source.mp4")
	generate(t, tools, "-f", "lavfi", "-i", "color=black:s=64x64:r=30:d=1", "-f", "lavfi", "-i", "color=white:s=64x64:r=30:d=1",
		"-filter_complex", "[0][1]concat", "-c:v", "libx264", "-pix_fmt", "yuv420p", src)
	probe, err := tools.ProbeMedia(ctx, src)
	testutil.NoError(t, err)
	cut, err := tools.EncodeExactCut(ctx, CutOptions{
		SourcePath: src, OutDir: filepath.Join(dir, "cut"), Settings: DefaultSettings(),
		SourceWidth: probe.Width, SourceHeight: probe.Height, SourceFPS: probe.FPS, EndMs: 1000,
	})
	testutil.NoError(t, err)

	trim := &Trim{EndMs: 1000}
	for name, cutPath := range map[string]string{"from the cut": cut.Path, "from the source": ""} {
		frame, err := tools.PickFrame(ctx, FramePick{SourcePath: src, CutPath: cutPath, Trim: trim, AtMs: 1000})
		if err != nil || frame == nil || frame.SourceMs != 966 {
			t.Fatalf("%s: frame %+v %v", name, frame, err)
		}
		if got := posterFrameNumber(t, tools, frame); got != 0 {
			t.Errorf("%s: the poster is not black", name)
		}
	}
	// Without the trim the same time shows the white frame.
	frame, err := tools.PickFrame(ctx, FramePick{SourcePath: src, AtMs: 1000})
	if err != nil || frame == nil || frame.SourceMs != 1000 || posterFrameNumber(t, tools, frame) == 0 {
		t.Fatalf("untrimmed: frame %+v %v", frame, err)
	}
}

func TestPickFrameAcrossFrameRates(t *testing.T) {
	tools := testTools(t)
	ctx := context.Background()
	const uneven = "if(lt(N,10),N*3003,30030+(N-10)*9999)"
	for _, tc := range []struct {
		name           string
		fps            float64
		frames         int
		retime         string
		output         []string
		startMs, endMs int64
		atMs           int64
		wantFrame      int
		wantSourceMs   int64
		wantUntrimmed  int
	}{
		{name: "30 fps end", fps: 30, frames: 36, startMs: 100, endMs: 1100, atMs: 1100, wantFrame: 32, wantSourceMs: 1066, wantUntrimmed: 33},
		{name: "30 fps start", fps: 30, frames: 36, startMs: 110, endMs: 1110, atMs: 0, wantFrame: 4, wantSourceMs: 133, wantUntrimmed: 0},
		// The cut's encoder rounds this frame half a frame later.
		{name: "between frame times", fps: 30, frames: 36, startMs: 510, endMs: 1190, atMs: 1000, wantFrame: 30, wantSourceMs: 1000, wantUntrimmed: 30},
		{name: "25 fps on the boundary", fps: 25, frames: 30, startMs: 200, endMs: 1000, atMs: 1000, wantFrame: 24, wantSourceMs: 960, wantUntrimmed: 25},
		{name: "slideshow", fps: 1, frames: 30, startMs: 2500, endMs: 6000, atMs: 6000, wantFrame: 5, wantSourceMs: 5000, wantUntrimmed: 6},
		{name: "long after the last frame", fps: 0.1, frames: 5, startMs: 0, endMs: 40_000, atMs: 39_000, wantFrame: 3, wantSourceMs: 30_000, wantUntrimmed: 3},
		{name: "variable frame rate", fps: 30, frames: 20, retime: uneven, startMs: 100, endMs: 1000, atMs: 1000, wantFrame: 15, wantSourceMs: 889, wantUntrimmed: 16},
		{name: "variable frame rate, first frame late", fps: 30, frames: 20, retime: uneven, startMs: 350, endMs: 1200, atMs: 350, wantFrame: 11, wantSourceMs: 444, wantUntrimmed: 10},
		{name: "coarse timescale", fps: 30, frames: 36, output: []string{"-video_track_timescale", "600"}, startMs: 100, endMs: 967, atMs: 967, wantFrame: 28, wantSourceMs: 933, wantUntrimmed: 29},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			src := filepath.Join(dir, "source.mp4")
			numberedVideo(t, tools, src, tc.fps, tc.frames, tc.retime, tc.output...)
			probe, err := tools.ProbeMedia(ctx, src)
			testutil.NoError(t, err)
			cut, err := tools.EncodeExactCut(ctx, CutOptions{
				SourcePath: src, OutDir: filepath.Join(dir, "cut"), Settings: DefaultSettings(),
				SourceWidth: probe.Width, SourceHeight: probe.Height, SourceFPS: probe.FPS, StartMs: tc.startMs, EndMs: tc.endMs,
			})
			testutil.NoError(t, err)
			inCut := videoFrameNumbers(t, tools, cut.Path)

			trim := &Trim{StartMs: tc.startMs, EndMs: tc.endMs}
			frame, err := tools.PickFrame(ctx, FramePick{SourcePath: src, CutPath: cut.Path, Trim: trim, AtMs: tc.atMs})
			testutil.NoError(t, err)
			if frame == nil {
				t.Fatal("no frame")
			}
			got := posterFrameNumber(t, tools, frame)
			if got != tc.wantFrame || frame.SourceMs != tc.wantSourceMs {
				t.Errorf("picked frame %d at %d ms, want %d at %d", got, frame.SourceMs, tc.wantFrame, tc.wantSourceMs)
			}
			if !slices.Contains(inCut, got) {
				t.Errorf("frame %d is not in the cut %v", got, inCut)
			}

			frame, err = tools.PickFrame(ctx, FramePick{SourcePath: src, AtMs: tc.atMs})
			testutil.NoError(t, err)
			if got := posterFrameNumber(t, tools, frame); got != tc.wantUntrimmed {
				t.Errorf("untrimmed frame %d, want %d", got, tc.wantUntrimmed)
			}
		})
	}
}

func TestPickFrameFindsNothing(t *testing.T) {
	tools := testTools(t)
	dir := t.TempDir()
	ctx := context.Background()
	audio := filepath.Join(dir, "audio.mp4")
	generate(t, tools, "-f", "lavfi", "-i", "sine=duration=1", "-c:a", "aac", audio)
	text := writeFile(t, filepath.Join(dir, "text.mp4"), []byte("not a video"))
	src := filepath.Join(dir, "source.mp4")
	numberedVideo(t, tools, src, 1, 3, "")
	for name, pick := range map[string]FramePick{
		"no video track":           {SourcePath: audio},
		"not an MP4":               {SourcePath: text},
		"range between two frames": {SourcePath: src, Trim: &Trim{StartMs: 1100, EndMs: 1900}},
	} {
		if frame, err := tools.PickFrame(ctx, pick); err != nil || frame != nil {
			t.Errorf("%s: %+v %v", name, frame, err)
		}
	}
}

// Frames stored out of order at the edge of the first read must not hide the
// one that is wanted.
func TestFrameIndexWidensItsSearch(t *testing.T) {
	tools := testTools(t)
	src := filepath.Join(t.TempDir(), "source.mp4")
	generate(t, tools, "-f", "lavfi", "-i", "testsrc2=s=64x64:r=1:d=60",
		"-c:v", "libx264", "-bf", "8", "-b_strategy", "0", "-x264-params", "b-pyramid=normal", "-g", "60", "-pix_fmt", "yuv420p", src)
	for atMs := int64(0); atMs < 60_000; atMs += 1700 {
		frame, err := tools.PickFrame(context.Background(), FramePick{SourcePath: src, AtMs: atMs})
		testutil.NoError(t, err)
		if want := atMs / 1000 * 1000; frame == nil || frame.SourceMs != want {
			t.Fatalf("at %d: %+v, want %d", atMs, frame, want)
		}
	}
}
