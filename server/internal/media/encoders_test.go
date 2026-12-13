package media

import (
	"reflect"
	"strings"
	"testing"
)

func settingsWith(codec Codec, accel Acceleration) Settings {
	s := DefaultSettings()
	s.VideoCodec, s.HardwareAcceleration = codec, accel
	return s
}

// The expectations are the argument lists for quality 22.
func TestEncoderVideoArgsMatchLegacy(t *testing.T) {
	cases := []struct {
		codec   Codec
		accel   Acceleration
		maxrate int
		want    string
	}{
		{CodecH264, AccelNone, 0, "-c:v libx264 -preset veryfast -crf 22 -pix_fmt yuv420p -sc_threshold 0"},
		{CodecHEVC, AccelNone, 0, "-c:v libx265 -preset veryfast -crf 22 -pix_fmt yuv420p -x265-params scenecut=0 -tag:v hvc1"},
		{CodecAV1, AccelNone, 0, "-c:v libsvtav1 -preset 8 -crf 22 -pix_fmt yuv420p -svtav1-params scd=0"},
		{CodecH264, AccelNone, 8000, "-c:v libx264 -preset veryfast -crf 22 -pix_fmt yuv420p -sc_threshold 0 -maxrate 8000k -bufsize 12000k"},
		{CodecH264, AccelNVENC, 0, "-c:v h264_nvenc -preset p5 -rc vbr -cq 22 -b:v 0 -pix_fmt yuv420p"},
		{CodecHEVC, AccelNVENC, 5000, "-c:v hevc_nvenc -preset p5 -rc vbr -cq 22 -b:v 0 -pix_fmt yuv420p -tag:v hvc1 -maxrate 5000k -bufsize 7500k"},
		{CodecAV1, AccelNVENC, 0, "-c:v av1_nvenc -preset p5 -rc vbr -cq 22 -b:v 0 -pix_fmt yuv420p"},
		{CodecH264, AccelQSV, 0, "-c:v h264_qsv -preset veryfast -global_quality 22 -pix_fmt nv12"},
		{CodecHEVC, AccelQSV, 0, "-c:v hevc_qsv -preset veryfast -global_quality 22 -pix_fmt nv12 -tag:v hvc1"},
		{CodecAV1, AccelQSV, 2500, "-c:v av1_qsv -preset veryfast -global_quality 22 -pix_fmt nv12 -maxrate 2500k -bufsize 3750k"},
		{CodecH264, AccelVAAPI, 0, "-c:v h264_vaapi -rc_mode VBR"},
		{CodecHEVC, AccelVAAPI, 1000, "-c:v hevc_vaapi -rc_mode VBR -tag:v hvc1 -b:v 1000k -maxrate 1000k -bufsize 1500k"},
		{CodecAV1, AccelVAAPI, 333, "-c:v av1_vaapi -rc_mode VBR -b:v 333k -maxrate 333k -bufsize 500k"},
		{CodecH264, AccelVideoToolbox, 0, "-c:v h264_videotoolbox -q:v 57 -pix_fmt yuv420p"},
		{CodecHEVC, AccelVideoToolbox, 0, "-c:v hevc_videotoolbox -q:v 57 -pix_fmt yuv420p -tag:v hvc1"},
	}
	for _, tc := range cases {
		got, err := encoderVideoArgs(settingsWith(tc.codec, tc.accel), "", tc.maxrate)
		if err != nil {
			t.Errorf("%s/%s: %v", tc.codec, tc.accel, err)
			continue
		}
		if strings.Join(got, " ") != tc.want {
			t.Errorf("%s/%s/%d:\n got %s\nwant %s", tc.codec, tc.accel, tc.maxrate, strings.Join(got, " "), tc.want)
		}
	}
	if _, err := encoderVideoArgs(settingsWith(CodecAV1, AccelVideoToolbox), "", 0); err == nil {
		t.Error("av1 on videotoolbox should have no encoder")
	}
	// A tier codec overrides the default.
	got, _ := encoderVideoArgs(settingsWith(CodecH264, AccelNone), CodecAV1, 0)
	if got[1] != "libsvtav1" {
		t.Errorf("override ignored: %v", got)
	}
	// VideoToolbox quality is clamped to 1..100.
	s := settingsWith(CodecH264, AccelVideoToolbox)
	for q, want := range map[int]string{51: "1", 10: "80", 0: "100"} {
		s.Quality = q
		got, _ := encoderVideoArgs(s, "", 0)
		if got[3] != want {
			t.Errorf("videotoolbox quality %d -> %s, want %s", q, got[3], want)
		}
	}
}

func TestEncoderNames(t *testing.T) {
	if EncoderName(CodecAV1, AccelVideoToolbox) != "av1_videotoolbox" {
		t.Error("missing combination name")
	}
	if EncoderName(CodecHEVC, AccelNone) != "libx265" {
		t.Error("software hevc name")
	}
	vaapi := settingsWith(CodecH264, AccelVAAPI)
	if got := encoderGlobalArgs(vaapi); !reflect.DeepEqual(got, []string{"-vaapi_device", DefaultVAAPIDevice}) {
		t.Errorf("vaapi global args %v", got)
	}
	if got := videoFilterChain(vaapi, []string{"scale=-2:720"}); got != "scale=-2:720,format=nv12,hwupload" {
		t.Errorf("vaapi chain %q", got)
	}
	if encoderGlobalArgs(DefaultSettings()) != nil || videoFilterChain(DefaultSettings(), []string{"a", "b"}) != "a,b" {
		t.Error("software must add nothing")
	}
}

func TestRenditionArgs(t *testing.T) {
	s := DefaultSettings()
	fps := 60.0
	step := EffectiveLadder(s, 1080, &fps)[1] // 720p60
	got, err := renditionArgs(s, 4, "/src/in.mp4", step, &Trim{StartMs: 1500, EndMs: 4250})
	if err != nil {
		t.Fatal(err)
	}
	want := "-ss 1.5 -f mov -format_whitelist mov -protocol_whitelist file -enable_drefs 0 -i file:/src/in.mp4 -t 2.75 -map 0:v:0 -map 0:a:0? " +
		"-c:v libx264 -preset veryfast -crf 22 -pix_fmt yuv420p -sc_threshold 0 -maxrate 5000k -bufsize 7500k " +
		"-vf scale=-2:720:flags=lanczos -g 120 -keyint_min 120 -force_key_frames expr:gte(t,n_forced*2) " +
		"-c:a aac -b:a 128k -ac 2 -threads 4 -movflags +faststart media.mp4"
	if strings.Join(got, " ") != want {
		t.Errorf("\n got %s\nwant %s", strings.Join(got, " "), want)
	}

	vaapi := settingsWith(CodecHEVC, AccelVAAPI)
	thirty := 120.0
	step = EffectiveLadder(vaapi, 480, &thirty)[0] // 480p capped at 30
	got, _ = renditionArgs(vaapi, 4, "in", step, nil)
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
		if !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s:\n got %+v\nwant %+v", tc.name, got, tc.want)
		}
	}
}

func TestEncodeFingerprint(t *testing.T) {
	s := DefaultSettings()
	facts := FingerprintFacts{Height: 720, SourceFPS: 30}
	original := EncodeFingerprint(s, facts)
	start, end := int64(1000), int64(5000)
	facts.TrimStartMs, facts.TrimEndMs = &start, &end
	if original == EncodeFingerprint(s, facts) {
		t.Error("trim missed")
	}
	facts = FingerprintFacts{Height: 720, SourceFPS: 30}
	s.Quality++
	if original == EncodeFingerprint(s, facts) {
		t.Error("quality change missed")
	}
	s.Quality--
	if original == EncodeFingerprint(s, FingerprintFacts{Height: 240}) {
		t.Error("ladder change missed")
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
	step := exactCutStep(1921, 1081, &fps)
	if step.Height != 1080 || step.FPS != 60 || step.Codec != CodecH264 || step.Name != "cut" || step.CapFPS || step.OG {
		t.Fatalf("step %+v", step)
	}
	// 1921*1081*60*0.15/1000 = 18689.4 -> 18689
	if step.Tier.MaxrateKbps != 18689 {
		t.Fatalf("maxrate %d", step.Tier.MaxrateKbps)
	}
	if small := exactCutStep(320, 240, nil); small.FPS != 30 || small.Tier.MaxrateKbps != cutMinMaxrateKbps {
		t.Fatalf("small %+v", small)
	}
	if huge := exactCutStep(7680, 4320, &fps); huge.Tier.MaxrateKbps != cutMaxMaxrateKbps {
		t.Fatalf("huge %+v", huge)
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
		{"index":0,"codec_type":"video","codec_name":"h264","profile":"High","level":42,"width":1920,"height":1080,"avg_frame_rate":"60000/1001","pix_fmt":"yuv420p"},
		{"index":"x","codec_type":"audio","codec_name":"aac","profile":"HE-AAC"},
		{"index":2,"codec_type":"audio","codec_name":"ac3"},
		"garbage"]}`))
	if !ok {
		t.Fatal("parse failed")
	}
	probe, err := mediaProbeFrom(out)
	if err != nil {
		t.Fatal(err)
	}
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

	level := 120
	cases := []struct {
		s    ProbeStream
		want string
	}{
		{ProbeStream{CodecName: "hevc", CodecTagString: "hev1", Level: &level}, "hev1.1.6.L120.B0"},
		{ProbeStream{CodecName: "hevc", CodecTagString: "hvc1", Level: &level}, "hvc1.1.6.L120.B0"},
		{ProbeStream{CodecName: "av1", PixFmt: "yuv420p10le", Level: new(8)}, "av01.0.08M.10"},
		{ProbeStream{CodecName: "h264", Profile: "Unknown", Level: &level}, ""},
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

func TestJPEGQScale(t *testing.T) {
	for q, want := range map[int]int{100: 2, 90: 2, 85: 2, 82: 3, 75: 4, 50: 8, 25: 16, 10: 31} {
		if got := jpegQScale(q); got != want {
			t.Errorf("quality %d -> qscale %d, want %d", q, got, want)
		}
	}
}
