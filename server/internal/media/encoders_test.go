package media

import (
	"encoding/json"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/elster-works/funkbild/server/internal/testutil"
)

func settingsWith(codec Codec, accel Acceleration) Settings {
	s := DefaultSettings()
	s.VideoCodec, s.HardwareAcceleration = codec, accel
	return s
}

func TestEncoderVideoArgs(t *testing.T) {
	cases := []struct {
		codec Codec
		accel Acceleration
		rate  int
		hdr   bool
		want  string
	}{
		{CodecH264, AccelNone, 8000, false, "-c:v libx264 -preset veryfast -sc_threshold 0 -pix_fmt yuv420p -b:v 8000k -maxrate 8000k -bufsize 12000k"},
		{CodecHEVC, AccelNone, 5000, false, "-c:v libx265 -preset veryfast -x265-params scenecut=0 -pix_fmt yuv420p -tag:v hvc1 -b:v 5000k -maxrate 5000k -bufsize 7500k"},
		{CodecHEVC, AccelNone, 5000, true, "-c:v libx265 -preset veryfast -x265-params scenecut=0 -pix_fmt yuv420p10le -tag:v hvc1 -profile:v main10 -b:v 5000k -maxrate 5000k -bufsize 7500k"},
		{CodecAV1, AccelNone, 2500, false, "-c:v libsvtav1 -preset 8 -svtav1-params scd=0 -pix_fmt yuv420p -b:v 2500k"},
		{CodecH264, AccelNVENC, 8000, false, "-c:v h264_nvenc -preset p5 -rc vbr -pix_fmt yuv420p -b:v 8000k -maxrate 8000k -bufsize 12000k"},
		{CodecHEVC, AccelNVENC, 5000, true, "-c:v hevc_nvenc -preset p5 -rc vbr -pix_fmt p010le -tag:v hvc1 -profile:v main10 -b:v 5000k -maxrate 5000k -bufsize 7500k"},
		{CodecAV1, AccelNVENC, 333, false, "-c:v av1_nvenc -preset p5 -rc vbr -pix_fmt yuv420p -b:v 333k -maxrate 333k -bufsize 500k"},
		{CodecH264, AccelQSV, 8000, false, "-c:v h264_qsv -preset veryfast -pix_fmt nv12 -b:v 7920k -maxrate 8000k -bufsize 12000k"},
		{CodecHEVC, AccelQSV, 100, true, "-c:v hevc_qsv -preset veryfast -pix_fmt p010le -tag:v hvc1 -profile:v main10 -b:v 99k -maxrate 100k -bufsize 150k"},
		{CodecAV1, AccelQSV, 2500, false, "-c:v av1_qsv -preset veryfast -pix_fmt nv12 -b:v 2475k -maxrate 2500k -bufsize 3750k"},
		{CodecH264, AccelVAAPI, 1000, false, "-c:v h264_vaapi -rc_mode VBR -b:v 1000k -maxrate 1000k -bufsize 1500k"},
		{CodecHEVC, AccelVAAPI, 1000, true, "-c:v hevc_vaapi -rc_mode VBR -tag:v hvc1 -profile:v main10 -b:v 1000k -maxrate 1000k -bufsize 1500k"},
		{CodecAV1, AccelVAAPI, 333, false, "-c:v av1_vaapi -rc_mode VBR -b:v 333k -maxrate 333k -bufsize 500k"},
		{CodecH264, AccelVideoToolbox, 8000, false, "-c:v h264_videotoolbox -pix_fmt yuv420p -b:v 8000k -maxrate 8000k -bufsize 12000k"},
		{CodecHEVC, AccelVideoToolbox, 8000, false, "-c:v hevc_videotoolbox -pix_fmt yuv420p -tag:v hvc1 -b:v 8000k -maxrate 8000k -bufsize 12000k"},
	}
	for _, tc := range cases {
		got, err := encoderVideoArgs(settingsWith(tc.codec, tc.accel), "", tc.rate, tc.hdr)
		if err != nil {
			t.Errorf("%s/%s: %v", tc.codec, tc.accel, err)
			continue
		}
		if name := EncoderName(tc.codec, tc.accel); len(got) < 2 || got[1] != name {
			t.Errorf("reported encoder %q disagrees with arguments %v", name, got)
		}
		if strings.Join(got, " ") != tc.want {
			t.Errorf("%s/%s/%d:\n got %s\nwant %s", tc.codec, tc.accel, tc.rate, strings.Join(got, " "), tc.want)
		}
	}
	if _, err := encoderVideoArgs(settingsWith(CodecAV1, AccelVideoToolbox), "", 1000, false); err == nil {
		t.Error("av1 on videotoolbox should have no encoder")
	}
	// A tier codec overrides the default.
	got, _ := encoderVideoArgs(settingsWith(CodecH264, AccelNone), CodecAV1, 1000, false)
	if got[1] != "libsvtav1" {
		t.Errorf("override ignored: %v", got)
	}
}

// Every software encoder accepts its arguments and lands near the tier's
// bitrate, on a picture that would need far less at a fixed quality.
func TestEncodersFollowTheBitrate(t *testing.T) {
	tools := testTools(t)
	src := filepath.Join(t.TempDir(), "calm.mp4")
	testutil.NoError(t, tools.RunFFmpeg(t.Context(), FFmpegRun{Timeout: time.Minute, Args: []string{
		"-f", "lavfi", "-i", "testsrc2=s=640x360:r=30:d=6", "-c:v", "libx264", "-preset", "ultrafast", "-crf", "10", "-pix_fmt", "yuv420p", src,
	}}))
	for _, codec := range Codecs {
		t.Run(string(codec), func(t *testing.T) {
			t.Parallel()
			const rate = 1500
			s := settingsWith(codec, AccelNone)
			s.Tiers = []Tier{{Height: 360, MaxFPS: 30, MaxrateKbps: rate}}
			fps := 30.0
			out, err := tools.EncodeRendition(t.Context(), EncodeOptions{
				SrcPath: src, OutDir: t.TempDir(), Settings: s, Step: EffectiveLadder(s, 360, &fps)[0], DurationMs: 6000,
			})
			testutil.NoError(t, err)
			if kbps := out.SizeBytes * 8 / out.DurationMs; kbps < rate*7/10 || kbps > rate*13/10 {
				t.Errorf("%d kbps, want about %d", kbps, rate)
			}
		})
	}
}

func TestRenditionArgs(t *testing.T) {
	s := DefaultSettings()
	fps := 60.0
	step := EffectiveLadder(s, 1080, &fps)[1] // 720p60
	got, err := renditionArgs(s, 4, "/src/in.mp4", step, &Trim{StartMs: 1500, EndMs: 4250})
	testutil.NoError(t, err)
	want := "-ss 1.5 -f mov -format_whitelist mov -protocol_whitelist file -enable_drefs 0 -i file:/src/in.mp4 -t 2.75 -map 0:v:0 -map 0:a:0? " +
		"-c:v libx264 -preset veryfast -sc_threshold 0 -pix_fmt yuv420p -b:v 5000k -maxrate 5000k -bufsize 7500k " +
		"-vf scale=-2:720:flags=lanczos -g 120 -keyint_min 120 -force_key_frames expr:gte(t,n_forced*2) " +
		"-c:a aac -b:a 128k -ac 2 -threads 4 -movflags +faststart media.mp4"
	if strings.Join(got, " ") != want {
		t.Errorf("\n got %s\nwant %s", strings.Join(got, " "), want)
	}

	vaapi := settingsWith(CodecHEVC, AccelVAAPI)
	thirty := 120.0
	step = EffectiveLadder(vaapi, 480, &thirty)[0] // 480p capped at 30
	got, err = renditionArgs(vaapi, 4, "in", step, nil)
	testutil.NoError(t, err)
	want = "-vaapi_device /dev/dri/renderD128 -f mov -format_whitelist mov -protocol_whitelist file -enable_drefs 0 -i file:in -map 0:v:0 -map 0:a:0? " +
		"-c:v hevc_vaapi -rc_mode VBR -tag:v hvc1 -b:v 2500k -maxrate 2500k -bufsize 3750k " +
		"-vf scale=-2:480:flags=lanczos,fps=30,format=nv12,hwupload -g 60 -keyint_min 60 -force_key_frames expr:gte(t,n_forced*2) " +
		"-c:a aac -b:a 128k -ac 2 -movflags +faststart media.mp4"
	if strings.Join(got, " ") != want {
		t.Errorf("vaapi:\n got %s\nwant %s", strings.Join(got, " "), want)
	}
}

func TestEffectiveLadder(t *testing.T) {
	f := func(v float64) *float64 { return &v }
	type out struct {
		name   string
		height int
		fps    int
		capFPS bool
		codec  Codec
		mr     int
		og     bool
	}
	summarize := func(steps []LadderStep) []out {
		var o []out
		for _, s := range steps {
			o = append(o, out{s.Name, s.Height, s.FPS, s.CapFPS, s.Codec, s.Tier.MaxrateKbps, s.OG})
		}
		return o
	}
	def := DefaultSettings()
	cases := []struct {
		name   string
		s      Settings
		height int
		fps    *float64
		want   []out
	}{
		{"1080p60 source", def, 1080, f(59.94), []out{
			{"1080p", 1080, 60, false, CodecH264, 8000, true},
			{"720p", 720, 60, false, CodecH264, 5000, false},
			{"480p", 480, 30, true, CodecH264, 2500, false},
		}},
		{"short source drops taller tiers; tallest becomes og", def, 720, f(24), []out{
			{"720p", 720, 24, false, CodecH264, 5000, true},
			{"480p", 480, 24, false, CodecH264, 2500, false},
		}},
		{"unknown fps caps", def, 1080, nil, []out{
			{"1080p", 1080, 60, true, CodecH264, 8000, true},
			{"720p", 720, 60, true, CodecH264, 5000, false},
			{"480p", 480, 30, true, CodecH264, 2500, false},
		}},
		{"tiers collapsing keep highest maxrate and inherit og", Settings{VideoCodec: CodecH264, Tiers: []Tier{
			{Height: 720, MaxFPS: 60, MaxrateKbps: 4000, OG: true},
			{Height: 720, MaxFPS: 30, MaxrateKbps: 6000},
		}}, 1080, f(24), []out{
			{"720p", 720, 24, false, CodecH264, 6000, true},
		}},
		{"same height different fps and codecs get suffixes", Settings{VideoCodec: CodecH264, Tiers: []Tier{
			{Height: 1080, MaxFPS: 30, MaxrateKbps: 6000},
			{Height: 1080, MaxFPS: 60, MaxrateKbps: 9000},
			{Height: 1080, MaxFPS: 60, MaxrateKbps: 7000, Codec: CodecHEVC},
		}}, 1080, f(60), []out{
			{"1080p60-h264", 1080, 60, false, CodecH264, 9000, true},
			{"1080p60-hevc", 1080, 60, false, CodecHEVC, 7000, false},
			{"1080p30", 1080, 30, true, CodecH264, 6000, false},
		}},
	}
	for _, tc := range cases {
		got := summarize(EffectiveLadder(tc.s, tc.height, tc.fps))
		if !slices.Equal(got, tc.want) {
			t.Errorf("%s:\n got %+v\nwant %+v", tc.name, got, tc.want)
		}
	}
}

func TestEncodeFingerprint(t *testing.T) {
	facts := FingerprintFacts{Height: 480, SourceFPS: 30}
	s := DefaultSettings()
	// Clips store this text: a change here encodes all of them again.
	original := EncodeFingerprint(s, facts)
	if want := `{"a":128,"cut":null,"steps":[{"n":"480p","h":480,"fps":30,"cap":false,"mr":2500,"c":"h264","og":true}]}`; original != want {
		t.Errorf("fingerprint %s, want %s", original, want)
	}
	start, end := int64(1000), int64(5000)
	if EncodeFingerprint(s, FingerprintFacts{Height: 480, SourceFPS: 30, TrimStartMs: &start, TrimEndMs: &end}) == original {
		t.Error("trim missed")
	}
	if EncodeFingerprint(s, FingerprintFacts{Height: 240}) == original {
		t.Error("ladder change missed")
	}
	bitrate := DefaultSettings()
	bitrate.Tiers[2].MaxrateKbps++
	if EncodeFingerprint(bitrate, facts) == original {
		t.Error("bitrate change missed")
	}
	// Neither the encoder nor a tier this clip doesn't get makes it outdated.
	other := settingsWith(CodecH264, AccelQSV)
	other.Tiers[0].MaxrateKbps++
	if got := EncodeFingerprint(other, facts); got != original {
		t.Errorf("fingerprint %s changed with unrelated settings", got)
	}
}

func TestReusableSteps(t *testing.T) {
	ladder := func(tiers ...Tier) Settings {
		s := DefaultSettings()
		s.Tiers = tiers
		return s
	}
	high := Tier{Height: 1080, MaxFPS: 60, MaxrateKbps: 8000}
	low := Tier{Height: 1080, MaxFPS: 30, MaxrateKbps: 4000}
	hevc := Tier{Height: 1080, MaxFPS: 60, MaxrateKbps: 8000, Codec: CodecHEVC}
	hdr := hevc
	hdr.HDR = true
	preview := low
	preview.OG = true
	faster := low
	faster.MaxrateKbps++
	audio := ladder(high, low)
	audio.AudioBitrateKbps++

	sdr := FingerprintFacts{Height: 1080, SourceFPS: 60}
	pq := FingerprintFacts{Height: 1080, SourceFPS: 60, SourceHDR: true}
	start, end, later := int64(0), int64(1000), int64(2000)
	cut := FingerprintFacts{Height: 1080, SourceFPS: 60, TrimStartMs: &start, TrimEndMs: &end}
	recut := FingerprintFacts{Height: 1080, SourceFPS: 60, TrimStartMs: &start, TrimEndMs: &later}
	cases := []struct {
		name     string
		old, new Settings
		was, is  FingerprintFacts
		want     map[string]string
	}{
		{"a dropped tier renames its sibling", ladder(high, low), ladder(high), sdr, sdr, map[string]string{"1080p": "1080p60"}},
		{"an added tier too", ladder(high), ladder(high, low), sdr, sdr, map[string]string{"1080p60": "1080p"}},
		{"another link preview tier", ladder(high, low), ladder(high, preview), sdr, sdr,
			map[string]string{"1080p60": "1080p60", "1080p30": "1080p30"}},
		{"another bitrate", ladder(high, low), ladder(high, faster), sdr, sdr, map[string]string{"1080p60": "1080p60"}},
		{"another codec", ladder(high), ladder(hevc), sdr, sdr, map[string]string{}},
		{"the same cut", ladder(high, low), ladder(high), cut, cut, map[string]string{"1080p": "1080p60"}},
		{"another cut", ladder(high, low), ladder(high), cut, recut, nil},
		{"a new cut", ladder(high, low), ladder(high), sdr, cut, nil},
		{"another audio bitrate", ladder(high, low), audio, sdr, sdr, nil},
		// An HDR rendition never stands in for the SDR one of the same codec.
		{"HDR turned off", ladder(hdr), ladder(hevc), pq, pq, map[string]string{"1080p": "1080p"}},
		{"HDR turned on", ladder(hevc), ladder(hdr), pq, pq, map[string]string{"1080p": "1080p"}},
		{"a source found to be HDR", ladder(high), ladder(high), sdr, pq, nil},
	}
	for _, tc := range cases {
		got := ReusableSteps(EncodeFingerprint(tc.old, tc.was), tc.new, tc.is)
		if !maps.Equal(got, tc.want) || (got == nil) != (tc.want == nil) {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
		}
	}
	if got := ReusableSteps("source-only", ladder(high), sdr); got != nil {
		t.Errorf("no ladder: got %v", got)
	}
}

func TestPersistedSourceFPS(t *testing.T) {
	if PersistedSourceFPS(nil) != 0 {
		t.Error("nil fps")
	}
	v := 29.97
	if PersistedSourceFPS(&v) != 30 {
		t.Error("rounding")
	}
}

func TestExactCutStep(t *testing.T) {
	fps := 59.94
	step := exactCutStep(1921, 1081, &fps, 0)
	if step.Height != 1080 || step.FPS != 60 || step.Codec != CodecH264 || step.Name != "cut" || step.CapFPS || step.OG {
		t.Fatalf("step %+v", step)
	}
	// 1921*1081*60*0.15/1000 = 18689.4 -> 18689
	if step.Tier.MaxrateKbps != 18689 {
		t.Fatalf("maxrate %d", step.Tier.MaxrateKbps)
	}
	if small := exactCutStep(320, 240, nil, 0); small.FPS != 30 || small.Tier.MaxrateKbps != cutMinRateKbps {
		t.Fatalf("small %+v", small)
	}
	if huge := exactCutStep(7680, 4320, &fps, 0); huge.Tier.MaxrateKbps != cutMaxRateKbps {
		t.Fatalf("huge %+v", huge)
	}
	// The cut of a small file stays small; a large one changes nothing.
	thirty := 30.0
	for _, tc := range []struct {
		width, height, sourceKbps, want int
	}{
		{640, 360, 700, 1400},
		// A mostly still recording keeps enough for its busy seconds.
		{1920, 1080, 1500, 4665},
		{1920, 1080, 3000, 6000},
		{3840, 2160, 1500, 18662},
	} {
		if got := exactCutStep(tc.width, tc.height, &thirty, tc.sourceKbps).Tier.MaxrateKbps; got != tc.want {
			t.Errorf("%dx%d from %d kbps: %d kbps, want %d", tc.width, tc.height, tc.sourceKbps, got, tc.want)
		}
	}
	if high := exactCutStep(1921, 1081, &fps, 50_000); high.Tier.MaxrateKbps != 18689 {
		t.Fatalf("high %+v", high)
	}
}

func TestTranscodeTimeout(t *testing.T) {
	if TranscodeTimeout(1000) != minTranscodeTimeout || TranscodeTimeout(24*3600*1000) != maxTranscodeTimeout {
		t.Error("clamping")
	}
	if got := TranscodeTimeout(3 * 60 * 1000); got.Minutes() != 90 {
		t.Errorf("3 min clip -> %v", got)
	}
}

func TestProbeParsingAndCodecStrings(t *testing.T) {
	out, ok := parseProbeJSON([]byte(`{"format":{"duration":"12.3456","start_time":5},"streams":[
		{"index":0,"codec_type":"video","codec_name":"h264","codec_tag_string":"avc1","width":1920,"height":1080,"avg_frame_rate":"60000/1001","pix_fmt":"yuv420p",
			"extradata":"\n00000000: 0164 002a ffe1 0018 6764 002a acd9 4426  .d.*....gd.*..D&\n00000010: 4142                                     AB\n"},
		{"index":"x","codec_type":"audio","codec_name":"aac","profile":"HE-AAC"},
		{"index":2,"codec_type":"audio","codec_name":"ac3"},
		"garbage"]}`))
	if !ok {
		t.Fatal("parse failed")
	}
	probe, err := mediaProbeFrom(out)
	testutil.NoError(t, err)
	if probe.DurationMs != 12346 || probe.Width != 1920 || probe.VideoCodecString != "avc1.64002A" {
		t.Errorf("probe %+v", probe)
	}
	// The first audio stream has no usable index, so the AC-3 one counts.
	if probe.AudioCodec != "ac3" || probe.AudioCodecString != "ac-3" || probe.SourceCodecs() != "avc1.64002A,ac-3" {
		t.Errorf("audio %+v", probe)
	}
	if probe.FPS == nil || *probe.FPS < 59.93 || *probe.FPS > 59.95 {
		t.Errorf("fps %v", probe.FPS)
	}

	cases := []struct {
		s    ProbeStream
		want string
	}{
		{ProbeStream{CodecName: "h264", CodecTagString: "avc1", Extradata: []byte{1, 0x42, 0xc0, 0x1e}}, "avc1.42C01E"},
		{ProbeStream{CodecName: "h264", CodecTagString: "avc3", Extradata: []byte{1, 0x4d, 0x40, 0x28}}, "avc3.4D4028"},
		{ProbeStream{CodecName: "h264", CodecTagString: "avc1"}, ""},
		{ProbeStream{CodecName: "h264", CodecTagString: "avc1", Extradata: []byte{0, 0, 0, 1, 0x67}}, ""},
		{ProbeStream{CodecName: "hevc", CodecTagString: "hev1", Extradata: []byte{1, 0x01, 0x60, 0, 0, 0, 0xb0, 0, 0, 0, 0, 0, 120}}, "hev1.1.6.L120.B0"},
		{ProbeStream{CodecName: "hevc", CodecTagString: "hvc1", Extradata: []byte{1, 0x22, 0x20, 0, 0, 0, 0x90, 0x11, 0, 0, 0, 0, 153}}, "hvc1.2.4.H153.90.11"},
		{ProbeStream{CodecName: "hevc", CodecTagString: "dvh1", Extradata: []byte{1, 0x42, 0x20, 0, 0, 0, 0, 0, 0, 0, 0, 0, 93}}, "hvc1.A2.4.L93.0"},
		{ProbeStream{CodecName: "hevc", CodecTagString: "hvc1", Extradata: []byte{1, 0x01, 0x60}}, ""},
		{ProbeStream{CodecName: "av1", Extradata: []byte{0x81, 0x08, 0x4c, 0}}, "av01.0.08M.10"},
		{ProbeStream{CodecName: "av1", Extradata: []byte{0x81, 0x4d, 0xec, 0}}, "av01.2.13H.12"},
		{ProbeStream{CodecName: "av1", Extradata: []byte{0x0a, 0x0a, 0, 0}}, ""},
		{ProbeStream{CodecName: "vp9"}, ""},
	}
	for _, tc := range cases {
		if got := videoCodecString(&tc.s); got != tc.want {
			t.Errorf("%+v -> %q, want %q", tc.s, got, tc.want)
		}
	}
	for value, want := range map[string]any{"30/1": 30.0, "0/0": nil, "25": 25.0, "": nil, "abc": nil, "30/0": nil} {
		got := parseFrameRate(value)
		if (got == nil) != (want == nil) || (got != nil && *got != want.(float64)) {
			t.Errorf("parseFrameRate(%q) = %v", value, got)
		}
	}
	if _, err := mediaProbeFrom(&ProbeOutput{Streams: []ProbeStream{{CodecType: "audio", CodecName: "aac", Index: 0}}, FormatDuration: "1"}); err == nil {
		t.Error("audio-only accepted")
	}
	if _, err := mediaProbeFrom(&ProbeOutput{Streams: []ProbeStream{{CodecType: "video", CodecName: "h264", Width: 2, Height: 2}}, FormatDuration: "N/A"}); err == nil {
		t.Error("unknown duration accepted")
	}
}

// The web app reads the same files in mp4-fragment.test.ts: a preview stream
// and the source it stands for must report the same codec.
func TestCodecStringsOfRealFiles(t *testing.T) {
	tools := testTools(t)
	var expected map[string]string
	testutil.NoError(t, json.Unmarshal(readFile(t, "testdata/codecs/expected.json"), &expected))
	for name, want := range expected {
		probe, err := tools.ProbeMedia(t.Context(), filepath.Join("testdata/codecs", name))
		testutil.NoError(t, err)
		if probe.VideoCodecString != want {
			t.Errorf("%s: %q, want %q", name, probe.VideoCodecString, want)
		}
	}
}

func TestJPEGQScale(t *testing.T) {
	for q, want := range map[int]int{100: 2, 90: 2, 85: 2, 82: 3, 75: 4, 50: 8, 25: 16, 10: 31} {
		if got := jpegQScale(q); got != want {
			t.Errorf("quality %d -> qscale %d, want %d", q, got, want)
		}
	}
}
