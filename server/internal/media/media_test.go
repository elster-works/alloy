package media

import (
	"context"
	"errors"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/elster-works/funkbild/server/internal/blurhash"
	"github.com/elster-works/funkbild/server/internal/testutil"
)

// testVideo writes a 3s 640x360 30fps H.264 + AAC MP4. ffmpeg's default MP4
// layout puts the moov after the media data.
func testVideo(t *testing.T, tools *Tools, dir, source string) string {
	t.Helper()
	path := filepath.Join(dir, "source.mp4")
	generate(t, tools,
		"-f", "lavfi", "-i", source,
		"-f", "lavfi", "-i", "sine=frequency=440:sample_rate=48000:duration=3",
		"-c:v", "libx264", "-preset", "ultrafast", "-pix_fmt", "yuv420p",
		"-c:a", "aac", "-b:a", "96k", "-shortest", path)
	return path
}

func TestVideoPipeline(t *testing.T) {
	tools := testTools(t)
	dir := t.TempDir()
	ctx := context.Background()
	src := testVideo(t, tools, dir, "testsrc2=s=640x360:r=30:d=3")

	probe, err := tools.ProbeMedia(ctx, src)
	testutil.NoError(t, err)
	if probe.Width != 640 || probe.Height != 360 || probe.VideoCodec != "h264" || probe.AudioCodec != "aac" ||
		probe.FPS == nil || *probe.FPS != 30 || probe.DurationMs < 2900 || probe.DurationMs > 3100 {
		t.Fatalf("probe %+v", probe)
	}
	if !strings.HasPrefix(probe.VideoCodecString, "avc1.") || probe.AudioCodecString != "mp4a.40.2" {
		t.Fatalf("codec strings %q %q", probe.VideoCodecString, probe.AudioCodecString)
	}

	t.Run("faststart", func(t *testing.T) {
		if readMP4Layout(src) != layoutTrailingMoov {
			t.Fatal("fixture should have a trailing moov")
		}
		out := filepath.Join(dir, "faststart.mp4")
		got, err := tools.FaststartPath(ctx, src, out, "video/mp4")
		if err != nil || got != out {
			t.Fatalf("faststart: %q %v", got, err)
		}
		if readMP4Layout(out) != layoutStreamable {
			t.Fatal("remux is not streamable")
		}
		if again, _ := tools.FaststartPath(ctx, out, filepath.Join(dir, "again.mp4"), "video/mp4"); again != out {
			t.Fatal("streamable file was remuxed")
		}
		if other, _ := tools.FaststartPath(ctx, src, out, "video/webm"); other != src {
			t.Fatal("non-mp4 was remuxed")
		}
	})

	t.Run("rendition", func(t *testing.T) {
		s := DefaultSettings()
		s.Tiers = []Tier{{Height: 240, MaxFPS: 15, MaxrateKbps: 600}}
		ladder := EffectiveLadder(s, probe.Height, probe.FPS)
		if len(ladder) != 1 || !ladder[0].CapFPS {
			t.Fatalf("ladder %+v", ladder)
		}
		var progress []float64
		out, err := tools.EncodeRendition(ctx, EncodeOptions{
			SrcPath: src, OutDir: filepath.Join(dir, "r240"), Settings: s, Step: ladder[0],
			DurationMs: probe.DurationMs, OnProgress: func(f float64) { progress = append(progress, f) },
		})
		testutil.NoError(t, err)
		if out.Height != 240 || out.Width != 426 || out.FPS != 15 || out.SizeBytes == 0 ||
			!strings.HasPrefix(out.Codecs, "avc1.") || !strings.HasSuffix(out.Codecs, ",mp4a.40.2") {
			t.Fatalf("rendition %+v", out)
		}
		if readMP4Layout(out.Path) != layoutStreamable {
			t.Fatal("rendition is not faststart")
		}
		if len(progress) == 0 || progress[len(progress)-1] < 0.9 {
			t.Fatalf("progress %v", progress)
		}
	})

	t.Run("hardware failure falls back to software", func(t *testing.T) {
		s := DefaultSettings()
		s.HardwareAcceleration = AccelVAAPI
		s.VAAPIDevice = "/nonexistent/renderD999"
		s.Tiers = []Tier{{Height: 144, MaxFPS: 10, MaxrateKbps: 200}}
		failed := false
		out, err := tools.EncodeRendition(ctx, EncodeOptions{
			SrcPath: src, OutDir: filepath.Join(dir, "fallback"), Settings: s,
			Step: EffectiveLadder(s, probe.Height, probe.FPS)[0], DurationMs: probe.DurationMs,
			OnHardwareFailed: func() { failed = true },
		})
		if err != nil || !failed || out.Height != 144 {
			t.Fatalf("fallback: %+v %v failed=%v", out, err, failed)
		}
	})

	t.Run("exact cut", func(t *testing.T) {
		out, err := tools.EncodeExactCut(ctx, CutOptions{
			SourcePath: src, OutDir: filepath.Join(dir, "cut"), Settings: DefaultSettings(),
			SourceWidth: probe.Width, SourceHeight: probe.Height, SourceFPS: probe.FPS,
			StartMs: 500, EndMs: 1700,
		})
		testutil.NoError(t, err)
		if out.Width != 640 || out.Height != 360 || out.FPS != 30 || out.DurationMs < 1150 || out.DurationMs > 1250 ||
			!strings.HasPrefix(out.Codecs, "avc1.64") {
			t.Fatalf("cut %+v", out)
		}
	})

	t.Run("waveform", func(t *testing.T) {
		out := filepath.Join(dir, "waveform.m4a")
		testutil.NoError(t, tools.ExtractWaveformAudio(ctx, src, out, probe.DurationMs))
		probed, err := tools.Probe(ctx, out)
		if err != nil || len(probed.Streams) != 1 || probed.Streams[0].CodecName != "aac" {
			t.Fatalf("waveform %+v %v", probed, err)
		}
	})

	t.Run("poster and thumbnail variants", func(t *testing.T) {
		work := t.TempDir()
		poster, err := tools.ExtractPoster(ctx, src, work, PosterOptions{DurationMs: probe.DurationMs})
		if err != nil || poster == nil {
			t.Fatalf("poster %v %v", poster, err)
		}
		if codec, w, h := probeImage(t, tools, poster.JPEGPath); codec != "mjpeg" || w != 640 || h != 360 {
			t.Fatalf("poster %s %dx%d", codec, w, h)
		}
		if !blurhash.IsValid(poster.BlurHash) {
			t.Fatalf("blurhash %q", poster.BlurHash)
		}
		if entries, _ := os.ReadDir(work); len(entries) != 1 {
			t.Fatalf("work dir holds %d files, want only the poster", len(entries))
		}

		variants, err := tools.ThumbnailVariants(ctx, poster.JPEGPath, work)
		testutil.NoError(t, err)
		want := map[int][2]int{320: {320, 180}, 640: {640, 360}, 1280: {640, 360}} // never enlarged
		for _, v := range variants {
			codec, w, h := probeImage(t, tools, v.Path)
			if codec != "webp" || [2]int{w, h} != want[v.Width] {
				t.Errorf("variant %d: %s %dx%d", v.Width, codec, w, h)
			}
		}

		// Past the end: the last frame.
		frame, err := tools.PickFrame(ctx, FramePick{SourcePath: src, AtMs: 99_999})
		if err != nil || frame == nil || frame.SourceMs != 2966 {
			t.Fatalf("last frame %+v %v", frame, err)
		}
		late, err := tools.ExtractPoster(ctx, frame.Path, work, PosterOptions{At: &frame.At})
		if err != nil || late == nil {
			t.Fatalf("last frame poster %v %v", late, err)
		}
	})

	t.Run("cancellation stops ffmpeg", func(t *testing.T) {
		ctx, cancel := context.WithCancel(ctx)
		done := make(chan error, 1)
		go func() {
			done <- tools.RunFFmpeg(ctx, FFmpegRun{
				Timeout: time.Minute,
				Args:    []string{"-re", "-f", "lavfi", "-i", "testsrc2=s=320x240:r=30", "-f", "null", "-"},
			})
		}()
		time.Sleep(300 * time.Millisecond)
		cancel()
		select {
		case err := <-done:
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("err %v", err)
			}
		case <-time.After(KillGrace + 2*time.Second):
			t.Fatal("ffmpeg did not stop")
		}
	})
}

func TestPosterFallsBackToFirstBlankFrame(t *testing.T) {
	tools := testTools(t)
	dir := t.TempDir()
	src := testVideo(t, tools, dir, "color=c=black:s=320x240:r=30:d=3")
	poster, err := tools.ExtractPoster(context.Background(), src, dir, PosterOptions{DurationMs: 3000})
	if err != nil || poster == nil {
		t.Fatalf("poster %v %v", poster, err)
	}
	if filepath.Base(poster.JPEGPath) != "poster-0.jpg" {
		t.Fatalf("fallback should be the earliest blank frame, got %s", poster.JPEGPath)
	}
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "poster-") && e.Name() != "poster-0.jpg" {
			t.Errorf("leftover %s", e.Name())
		}
	}
	// An audio-only file has no frame at any candidate.
	audio := filepath.Join(dir, "audio.m4a")
	generate(t, tools, "-f", "lavfi", "-i", "sine=duration=1", "-c:a", "aac", audio)
	none, err := tools.ExtractPoster(context.Background(), audio, dir, PosterOptions{DurationMs: 1000})
	if err != nil || none != nil {
		t.Fatalf("audio-only: %v %v", none, err)
	}
}

func TestUniformCheck(t *testing.T) {
	flat := rawImage{Width: 2, Height: 2, Depth: 3, Pixels: []byte{10, 10, 10, 11, 11, 11, 10, 10, 10, 11, 11, 11}}
	if !isUniform(flat) {
		t.Error("near-flat sample not uniform")
	}
	edge := rawImage{Width: 2, Height: 1, Depth: 3, Pixels: []byte{0, 0, 0, 4, 0, 0}}
	if isUniform(edge) {
		t.Error("range 4 counted as uniform")
	}
	noisy := rawImage{Width: 4, Height: 1, Depth: 1, Pixels: []byte{0, 3, 0, 3}}
	if isUniform(noisy) {
		t.Error("stdev above 1 counted as uniform")
	}
}

func writeTestPNG(t *testing.T, path string, img image.Image) string {
	t.Helper()
	file, err := os.Create(path)
	testutil.NoError(t, err)
	defer file.Close()
	testutil.NoError(t, png.Encode(file, img))
	return path
}

func TestTransformImage(t *testing.T) {
	tools := testTools(t)
	dir := t.TempDir()
	ctx := context.Background()
	jpeg := filepath.Join(dir, "in.jpg")
	generate(t, tools, "-f", "lavfi", "-i", "testsrc2=s=800x600", "-frames:v", "1", "-update", "1", jpeg)
	alphaPNG := filepath.Join(dir, "alpha.png")
	generate(t, tools, "-f", "lavfi", "-i", "testsrc2=s=300x100,format=rgba,colorchannelmixer=aa=0.5", "-frames:v", "1", "-update", "1", alphaPNG)

	cases := []struct {
		name  string
		in    string
		ctype string
		tr    ImageTransform
		codec string
		w, h  int
	}{
		{"avatar", jpeg, ContentTypeJPEG, UserAvatar, "webp", 512, 512},
		{"banner", jpeg, ContentTypeJPEG, UserBanner, "webp", 1500, 375},
		{"hero cover", jpeg, ContentTypeJPEG, GameHero, "webp", 1920, 620},
		{"grid cover", jpeg, ContentTypeJPEG, GameGrid, "webp", 600, 900},
		{"logo inside shrinks", jpeg, ContentTypeJPEG, GameLogo, "webp", 600, 450},
		{"icon inside", alphaPNG, ContentTypePNG, GameIcon, "webp", 256, 85},
		{"logo inside never enlarges", alphaPNG, ContentTypePNG, ImageTransform{Width: 600, Height: 600, Fit: FitInside}, "webp", 300, 100},
		{"jpeg width bound", jpeg, ContentTypeJPEG, ImageTransform{Width: 1280, Fit: FitWidth, Format: FormatJPEG, Quality: 82}, "mjpeg", 800, 600},
		{"flattened png", alphaPNG, ContentTypePNG, ImageTransform{Width: 150, Height: 50, Format: FormatPNG, Background: "0x111111"}, "png", 150, 50},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			header, err := ValidateImageFile(tc.in, tc.ctype, 0)
			testutil.NoError(t, err)
			out := filepath.Join(dir, strings.ReplaceAll(tc.name, " ", "-")+".out")
			testutil.NoError(t, tools.TransformImage(ctx, tc.in, header, out, tc.tr))
			if codec, w, h := probeImage(t, tools, out); codec != tc.codec || w != tc.w || h != tc.h {
				t.Fatalf("got %s %dx%d, want %s %dx%d", codec, w, h, tc.codec, tc.w, tc.h)
			}
		})
	}

	// Flattening leaves no transparency: the half-transparent input is
	// composited onto the dark background.
	flat := decodePNG(t, filepath.Join(dir, "flattened-png.out"))
	if _, _, _, a := flat.At(10, 10).RGBA(); a != 0xffff {
		t.Fatalf("flattened pixel alpha %x", a)
	}

	// A truncated file fails the strict decode instead of coming out grey.
	data := readFile(t, jpeg)
	truncated := writeFile(t, filepath.Join(dir, "truncated.jpg"), data[:len(data)/2])
	header, err := ValidateImageFile(truncated, ContentTypeJPEG, 0)
	if err != nil {
		t.Fatal(err) // the header itself is intact
	}
	err = tools.TransformImage(ctx, truncated, header, filepath.Join(dir, "t.webp"), UserAvatar)
	if Kind(err) != FailureExit {
		t.Fatalf("truncated decode: %v", err)
	}
}

// The committed fixture is a 64x32 JPEG (left half red, right half blue,
// green block top-left) tagged EXIF orientation 6. Displayed, it is 32x64
// with red on top, blue below and the green block top-right.
func TestEXIFOrientationIsApplied(t *testing.T) {
	tools := testTools(t)
	dir := t.TempDir()
	ctx := context.Background()
	fixture := "testdata/orient6.jpg"
	header, err := ValidateImageFile(fixture, ContentTypeJPEG, 0)
	testutil.NoError(t, err)
	out := filepath.Join(dir, "oriented.png")
	testutil.NoError(t, tools.TransformImage(ctx, fixture, header, out, ImageTransform{Width: 32, Height: 64, Format: FormatPNG}))
	img := decodePNG(t, out)
	if b := img.Bounds(); b.Dx() != 32 || b.Dy() != 64 {
		t.Fatalf("oriented size %v", b)
	}
	near := func(c color.Color, r, g, b uint32) bool {
		cr, cg, cb, _ := c.RGBA()
		d := func(x, y uint32) bool { return max(x>>8, y)-min(x>>8, y) < 60 }
		return d(cr, r) && d(cg, g) && d(cb, b)
	}
	checks := []struct {
		x, y    int
		r, g, b uint32
		what    string
	}{
		{4, 20, 255, 0, 0, "red top"},
		{16, 50, 0, 0, 255, "blue bottom"},
		{29, 3, 0, 255, 0, "green block top-right"},
		{2, 3, 255, 0, 0, "red top-left"},
	}
	for _, c := range checks {
		if !near(img.At(c.x, c.y), c.r, c.g, c.b) {
			t.Errorf("%s: pixel (%d,%d) = %v", c.what, c.x, c.y, img.At(c.x, c.y))
		}
	}

	// Every orientation, in JPEG, PNG and WebP, matches what this ffmpeg's
	// own EXIF handling produces (ffmpeg 8 applies it for JPEG and PNG).
	plain := filepath.Join(dir, "plain.jpg")
	generate(t, tools, "-f", "lavfi", "-i", "testsrc2=s=48x24", "-frames:v", "1", "-update", "1", plain)
	plainPNG := filepath.Join(dir, "plain.png")
	generate(t, tools, "-i", plain, "-update", "1", plainPNG)
	plainWebP := filepath.Join(dir, "plain.webp")
	// Lossless from the PNG, so all three carry the same pixels.
	generate(t, tools, "-i", plainPNG, "-c:v", "libwebp", "-lossless", "1", "-f", "webp", plainWebP)
	jpegData, pngData, webpData := readFile(t, plain), readFile(t, plainPNG), readFile(t, plainWebP)
	for orientation := 1; orientation <= 8; orientation++ {
		tagged := writeFile(t, filepath.Join(dir, "o.jpg"), withJPEGOrientation(jpegData, orientation))
		h, err := ValidateImageFile(tagged, ContentTypeJPEG, 0)
		if err != nil || h.Orientation != orientation {
			t.Fatalf("orientation %d header %+v %v", orientation, h, err)
		}
		ours := filepath.Join(dir, "ours.png")
		tr := ImageTransform{Width: h.DisplayWidth(), Height: h.DisplayHeight(), Format: FormatPNG}
		testutil.NoError(t, tools.TransformImage(ctx, tagged, h, ours, tr))
		reference := filepath.Join(dir, "reference.png")
		generate(t, tools, "-i", tagged, "-update", "1", reference)
		if diff := maxPixelDiff(decodePNG(t, ours), decodePNG(t, reference)); diff > 24 {
			t.Errorf("jpeg orientation %d differs from ffmpeg's by %d", orientation, diff)
		}

		pngTagged := writeFile(t, filepath.Join(dir, "o.png"), withPNGOrientation(pngData, orientation))
		h, err = ValidateImageFile(pngTagged, ContentTypePNG, 0)
		if err != nil || h.Orientation != orientation {
			t.Fatalf("png orientation %d header %+v %v", orientation, h, err)
		}
		testutil.NoError(t, tools.TransformImage(ctx, pngTagged, h, ours, tr))
		if diff := maxPixelDiff(decodePNG(t, ours), decodePNG(t, reference)); diff > 24 {
			t.Errorf("png orientation %d differs by %d", orientation, diff)
		}

		webpTagged := writeFile(t, filepath.Join(dir, "o.webp"), withWebPEXIF(webpData, 48, 24, orientation))
		h, err = ValidateImageFile(webpTagged, ContentTypeWebP, 0)
		if err != nil || h.Orientation != orientation {
			t.Fatalf("webp orientation %d header %+v %v", orientation, h, err)
		}
		testutil.NoError(t, tools.TransformImage(ctx, webpTagged, h, ours, tr))
		if diff := maxPixelDiff(decodePNG(t, ours), decodePNG(t, reference)); diff > 24 {
			t.Errorf("webp orientation %d differs by %d", orientation, diff)
		}
	}
}

func maxPixelDiff(a, b image.Image) int {
	if a.Bounds() != b.Bounds() {
		return 1 << 16
	}
	worst := 0
	for y := a.Bounds().Min.Y; y < a.Bounds().Max.Y; y++ {
		for x := a.Bounds().Min.X; x < a.Bounds().Max.X; x++ {
			ar, ag, ab, _ := a.At(x, y).RGBA()
			br, bg, bb, _ := b.At(x, y).RGBA()
			for _, p := range [][2]uint32{{ar, br}, {ag, bg}, {ab, bb}} {
				worst = max(worst, int(max(p[0], p[1])-min(p[0], p[1]))>>8)
			}
		}
	}
	return worst
}

func TestImageBlurHash(t *testing.T) {
	tools := testTools(t)
	dir := t.TempDir()
	ctx := context.Background()

	// Below the sample size nothing is resampled, so the hash must equal
	// the Go encoder's on the same pixels.
	const w, h = 64, 36
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetNRGBA(x, y, color.NRGBA{uint8(x * 255 / (w - 1)), uint8(y * 255 / (h - 1)), uint8((x * y) % 256), 255})
		}
	}
	path := writeTestPNG(t, filepath.Join(dir, "gradient.png"), img)
	cx, cy := blurhash.Components(w, h)
	want := blurhash.Encode(img.Pix, w, h, cx, cy)
	got, err := tools.ImageBlurHash(ctx, path)
	testutil.NoError(t, err)
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}

	// A large image is downscaled to the 128px sample first.
	big := filepath.Join(dir, "big.jpg")
	generate(t, tools, "-f", "lavfi", "-i", "testsrc2=s=1920x1080", "-frames:v", "1", "-update", "1", big)
	hash, err := tools.ImageBlurHash(ctx, big)
	if err != nil || !blurhash.IsValid(hash) {
		t.Fatalf("big: %q %v", hash, err)
	}
	if _, err := tools.ImageBlurHash(ctx, writeFile(t, filepath.Join(dir, "x.gif"), []byte("GIF89a....."))); !errors.Is(err, ErrUnsupportedImage) {
		t.Fatalf("gif: %v", err)
	}
}

func TestPrepareScreenshot(t *testing.T) {
	tools := testTools(t)
	dir := t.TempDir()
	ctx := context.Background()
	limits := ScreenshotLimits{MaxBytes: 50 << 20, MaxPixels: 64_000_000}

	in := filepath.Join(dir, "shot.png")
	generate(t, tools, "-f", "lavfi", "-i", "testsrc2=s=2000x1000,format=rgba", "-frames:v", "1", "-update", "1", in)
	out := t.TempDir()
	shot, err := tools.PrepareScreenshot(ctx, in, ContentTypePNG, out, limits)
	testutil.NoError(t, err)
	if shot.Width != 2000 || shot.Height != 1000 || shot.PNGBytes == 0 || !blurhash.IsValid(shot.BlurHash) {
		t.Fatalf("screenshot %+v", shot)
	}
	if codec, w, h := probeImage(t, tools, shot.PNGPath); codec != "png" || w != 2000 || h != 1000 {
		t.Fatalf("full %s %dx%d", codec, w, h)
	}
	if codec, w, h := probeImage(t, tools, shot.ThumbnailPath); codec != "mjpeg" || w != 960 || h != 480 {
		t.Fatalf("thumb %s %dx%d", codec, w, h)
	}

	// An EXIF-rotated JPEG is stored upright.
	rotated := writeFile(t, filepath.Join(dir, "rot.jpg"), readFile(t, "testdata/orient6.jpg"))
	shot, err = tools.PrepareScreenshot(ctx, rotated, ContentTypeJPEG, t.TempDir(), limits)
	if err != nil || shot.Width != 32 || shot.Height != 64 {
		t.Fatalf("rotated %+v %v", shot, err)
	}
	if _, w, h := probeImage(t, tools, shot.PNGPath); w != 32 || h != 64 {
		t.Fatalf("rotated png %dx%d", w, h)
	}

	if _, err := tools.PrepareScreenshot(ctx, in, ContentTypeJPEG, t.TempDir(), limits); !errors.Is(err, ErrImageTypeMismatch) {
		t.Errorf("mismatch: %v", err)
	}
	if _, err := tools.PrepareScreenshot(ctx, in, ContentTypePNG, t.TempDir(), ScreenshotLimits{MaxBytes: 50 << 20, MaxPixels: 1_000_000}); !errors.Is(err, ErrImageTooLarge) {
		t.Errorf("pixel cap: %v", err)
	}
	if _, err := tools.PrepareScreenshot(ctx, in, ContentTypePNG, t.TempDir(), ScreenshotLimits{MaxBytes: 1024, MaxPixels: 64_000_000}); err == nil || !strings.HasPrefix(err.Error(), "Screenshot exceeds 0.0009765625 MiB") {
		t.Errorf("byte cap: %v", err)
	}
	anim := filepath.Join(dir, "anim.webp")
	generate(t, tools, "-f", "lavfi", "-i", "testsrc2=s=64x64:r=10", "-frames:v", "3", "-c:v", "libwebp_anim", anim)
	if _, err := tools.PrepareScreenshot(ctx, anim, ContentTypeWebP, t.TempDir(), limits); !errors.Is(err, ErrAnimatedImage) {
		t.Errorf("animated: %v", err)
	}
}

func TestProbeCapabilities(t *testing.T) {
	tools := testTools(t)
	ctx := context.Background()
	caps, err := tools.ProbeCapabilities(ctx, "", false)
	testutil.NoError(t, err)
	if caps.Version == nil || !strings.HasPrefix(*caps.Version, "ffmpeg version") || len(caps.Encoders) != len(Codecs)*len(Accelerations) {
		t.Fatalf("caps %+v", caps)
	}
	byName := map[string]EncoderProbe{}
	for _, e := range caps.Encoders {
		byName[e.Encoder] = e
	}
	if byName["libx264"].Status != EncoderOK {
		t.Errorf("libx264: %+v", byName["libx264"])
	}
	if p := byName["av1_videotoolbox"]; p.Status != EncoderMissing {
		t.Errorf("av1_videotoolbox: %+v", p)
	}
	if p := byName["h264_vaapi"]; p.Status == EncoderFailed && p.Error == "" {
		t.Errorf("failed probe without error: %+v", p)
	}

	cached, _ := tools.ProbeCapabilities(ctx, "", false)
	if !cached.ProbedAt.Equal(caps.ProbedAt) {
		t.Error("second call re-probed")
	}
	refreshed, _ := tools.ProbeCapabilities(ctx, "", true)
	if refreshed.ProbedAt.Equal(caps.ProbedAt) {
		t.Error("refresh served the cache")
	}

	missing := &Tools{FFmpeg: "/nonexistent/ffmpeg"}
	caps, err = missing.ProbeCapabilities(ctx, "", false)
	if err != nil || caps.Version != nil || caps.Encoders[0].Status != EncoderMissing {
		t.Fatalf("missing binary: %+v %v", caps, err)
	}
}

func TestResolveBinaryPaths(t *testing.T) {
	if ResolveFFmpegPath("/opt/ff/ffmpeg") != "/opt/ff/ffmpeg" {
		t.Error("explicit path ignored")
	}
	dir := t.TempDir()
	ffmpeg := writeFile(t, filepath.Join(dir, "ffmpeg"), nil)
	if got := ResolveFFprobePath("", ffmpeg); got != "ffprobe" {
		t.Errorf("missing sibling -> %q", got)
	}
	sibling := writeFile(t, filepath.Join(dir, "ffprobe"), nil)
	if got := ResolveFFprobePath("", ffmpeg); got != sibling {
		t.Errorf("sibling -> %q", got)
	}
	if got := ResolveFFprobePath("/x/ffprobe", ffmpeg); got != "/x/ffprobe" {
		t.Errorf("explicit -> %q", got)
	}
}
