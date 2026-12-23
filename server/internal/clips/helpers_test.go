package clips

import (
	"strings"
	"testing"
)

func TestSanitizeTag(t *testing.T) {
	cases := map[string]string{
		"#Ace":                  "ace",
		"##ACE_1":               "ace_1",
		"héllo-wörld!":          "héllowörld",
		"  ":                    "",
		"#":                     "",
		strings.Repeat("a", 60): strings.Repeat("a", 50),
		"Straße":                "straße",
		"日本語タグ":                 "日本語タグ",
		// Letters outside the BMP count once, although UTF-16 takes two units.
		strings.Repeat("𝒶", 60): strings.Repeat("𝒶", 50),
	}
	for in, want := range cases {
		if got := SanitizeTag(in); got != want {
			t.Errorf("SanitizeTag(%q) = %q, want %q", in, got, want)
		}
	}
	got := NormalizeTags([]string{"#Ace", "ace", "", "!!", "b", "c", "d", "e", "f", "g", "h", "i", "j", "k"})
	want := []string{"ace", "b", "c", "d", "e", "f", "g", "h", "i", "j"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("NormalizeTags = %v", got)
	}
}

func TestDownloadNames(t *testing.T) {
	if got := ContentDisposition("My clip: ünïcode (1)*'.mp4"); got !=
		`attachment; filename="My_clip_n_code_1_.mp4"; filename*=UTF-8''My%20clip%3A%20%C3%BCn%C3%AFcode%20%281%29%2A%27.mp4` {
		t.Errorf("ContentDisposition = %s", got)
	}
	cases := []struct {
		title, contentType, want string
	}{
		{`  a/b\c?d%e*f:g|h"i<j>k  `, "video/mp4", "a-b-c-d-e-f-g-h-i-j-k.mp4"},
		{"   ", "image/png", "id-1.png"},
		{"shot", "image/jpeg", "shot.jpg"},
		{"shot", "image/webp", "shot.webp"},
		{"x", "video/webm", "x.bin"},
		{"x", "", "x.bin"},
	}
	for _, c := range cases {
		var ct *string
		if c.contentType != "" {
			ct = &c.contentType
		}
		if got := DownloadFilename("id-1", c.title, ct); got != c.want {
			t.Errorf("DownloadFilename(%q, %q) = %q, want %q", c.title, c.contentType, got, c.want)
		}
	}
}

func TestResolveTrimRange(t *testing.T) {
	cases := []struct {
		start, end, duration int64
		want                 TrimRange
	}{
		{0, 500, 10000, TrimRange{Kind: TrimInvalid, Reason: "The trimmed range is too short"}},
		{0, 10000, 10000, TrimRange{Kind: TrimFull}},
		{40, 9960, 10000, TrimRange{Kind: TrimFull}},
		{-100, 20000, 10000, TrimRange{Kind: TrimFull}},
		{1000, 5000, 10000, TrimRange{Kind: TrimPartial, StartMs: 1000, EndMs: 5000}},
		// A minimum-length trim that overshoots the tail by a few ms is kept.
		{9030, 10030, 10000, TrimRange{Kind: TrimPartial, StartMs: 9030, EndMs: 10000}},
		// ...but not once the clamped range falls short of the tolerance.
		{9100, 10100, 10000, TrimRange{Kind: TrimInvalid, Reason: "The trimmed range is too short"}},
	}
	for _, c := range cases {
		if got := ResolveTrimRange(c.start, c.end, c.duration); got != c.want {
			t.Errorf("ResolveTrimRange(%d, %d, %d) = %+v, want %+v", c.start, c.end, c.duration, got, c.want)
		}
	}
	for _, c := range []struct {
		trimmed bool
		timeMs  int64
		want    bool
	}{
		{true, 999, false}, {true, 1000, true}, {true, 1999, true}, {true, 2000, false}, {true, 2001, false},
		{false, 0, true}, {false, 2000, true}, {false, 30000, true}, {false, 30001, false},
	} {
		if got := TrimShowsFrame(c.trimmed, 1000, 2000, c.timeMs, 30000); got != c.want {
			t.Errorf("TrimShowsFrame(trimmed %v, %d) = %v", c.trimmed, c.timeMs, got)
		}
	}
}
