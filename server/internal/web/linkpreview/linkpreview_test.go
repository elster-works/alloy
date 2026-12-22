package linkpreview

import (
	"os"
	"strings"
	"testing"
)

const origin = "https://funkbild.example"

// Expected values come from the web app's stableHash and oklchToHex run in
// Node (web/src/lib/contracts.ts).
func TestAccentColorMatchesJavaScript(t *testing.T) {
	for name, want := range map[string]string{
		"":                 "#00b2de",
		"  ":               "#00b2de",
		"Counter-Strike 2": "#968ff7",
		" Valorant ":       "#9390f8",
		"Elden Ring":       "#aba300",
		"🎮 Game":           "#00bb8c",
		"日本語":              "#60b65d",
		"Minecraft":        "#00b7ca",
	} {
		if got := AccentColor(name); got != want {
			t.Errorf("AccentColor(%q) = %s, want %s", name, got, want)
		}
	}
	for s, want := range map[string]uint32{"Counter-Strike 2": 944115765, "🎮 Game": 1534535808, "日本語": 25921943} {
		if got := StableHash(s); got != want {
			t.Errorf("StableHash(%q) = %d, want %d", s, got, want)
		}
	}

	raw, err := os.ReadFile("testdata/oklch_hues.txt")
	if err != nil {
		t.Fatal(err)
	}
	for hue, want := range strings.Split(strings.TrimSpace(string(raw)), ",") {
		if got := OKLCHToHex(0.7, 0.15, float64(hue)); got != want {
			t.Errorf("OKLCHToHex(0.7, 0.15, %d) = %s, want %s", hue, got, want)
		}
	}
}

func TestClipIDFromPath(t *testing.T) {
	for path, want := range map[string]string{
		"/games/cs2/clips/abc":                  "abc",
		"/games/cs2/clips/abc/":                 "abc",
		"/games/uncategorised/clips/abc":        "abc",
		"/games/x/clips/%41b":                   "%41b",
		"/games/cs2/clips/abc//":                "",
		"/games/cs2/clips/":                     "",
		"/games//clips/abc":                     "",
		"/games/cs2/clips/abc/edit":             "",
		"/games/a/b/clips/abc":                  "",
		"/library/clips/abc":                    "",
		"/games/cs2/clip/abc":                   "",
		"games/cs2/clips/abc":                   "",
		"/games/cs2/clips":                      "",
		"/games/cs2/clips/00000000-0000-0000-0": "00000000-0000-0000-0",
	} {
		if got := ClipIDFromPath(path); got != want {
			t.Errorf("ClipIDFromPath(%q) = %q, want %q", path, got, want)
		}
	}
}

func TestClipIDFromPermalink(t *testing.T) {
	for value, want := range map[string]string{
		origin + "/games/cs2/clips/abc":                 "abc",
		origin + "/games/cs2/clips/abc/?x=1#y":          "abc",
		"/games/cs2/clips/abc":                          "abc",
		"https://FUNKBILD.example/games/a/clips/b":      "b",
		"https://funkbild.example:443/games/a/clips/b":  "b",
		"https://funkbild.example:8443/games/a/clips/b": "",
		"::not a url":                             "",
		"https://evil.example/games/a/clips/b":    "",
		"//evil.example/games/a/clips/b":          "",
		"http://funkbild.example/games/a/clips/b": "",
		origin + "/u/someone":                     "",
		"%zz":                                     "",
	} {
		if got := ClipIDFromPermalink(value, origin); got != want {
			t.Errorf("ClipIDFromPermalink(%q) = %q, want %q", value, got, want)
		}
	}
}

func TestEncoding(t *testing.T) {
	if _, got := Provider("a b/c?d=é!~*'()&+#", origin); got != origin+"/u/a%20b%2Fc%3Fd%3D%C3%A9!~*'()%26%2B%23" {
		t.Errorf("profile URL = %q", got)
	}
	if got := OEmbedURL("https://x.example/a b~*", origin); got != origin+"/api/v1/oembed?url=https%3A%2F%2Fx.example%2Fa+b%7E*" {
		t.Errorf("oEmbed URL = %q", got)
	}
	if got := Origin("https://funkbild.example:8443/base/path/"); got != "https://funkbild.example:8443" {
		t.Errorf("Origin = %q", got)
	}
}

func TestBroadlyDecodable(t *testing.T) {
	for codecs, want := range map[string]bool{
		"":                                false,
		"avc1.64002a":                     true,
		"avc1.42C01E":                     true,
		"avc1.4d4028":                     true,
		"avc1.6e0028":                     false, // High 10
		"avc1.f4001f":                     false, // High 4:4:4
		"AVC1.64002A, mp4a.40.2":          true,
		"avc1.64002a,mp4a.40.2,mp4a.40.5": true,
		"hvc1.1.6.L93.B0":                 false,
		"avc1.64002a,opus":                false,
		"mp4a.40.2,avc1.64002a":           false,
	} {
		if got := BroadlyDecodable(codecs); got != want {
			t.Errorf("BroadlyDecodable(%q) = %v", codecs, got)
		}
	}
}

func TestVideoOf(t *testing.T) {
	base := func() *Clip {
		return &Clip{ID: "c1", MediaKind: "video", Width: 1920, Height: 1080,
			PlaybackVersion: "src", PlaybackContentType: "video/mp4", PlaybackCodecs: "avc1.64002a,mp4a.40.2"}
	}
	cases := []struct {
		name string
		edit func(*Clip)
		want *Video
	}{
		{"source", func(*Clip) {}, &Video{URL: origin + "/api/v1/clips/c1/media/source?v=src", Type: "video/mp4", Width: 1920, Height: 1080}},
		{"webm source", func(c *Clip) { c.PlaybackContentType = "video/webm" }, &Video{URL: origin + "/api/v1/clips/c1/media/source?v=src", Type: "video/webm", Width: 1920, Height: 1080}},
		{"mkv source", func(c *Clip) { c.PlaybackContentType = "video/x-matroska" }, nil},
		{"hevc source", func(c *Clip) { c.PlaybackCodecs = "hvc1.1" }, nil},
		{"no source", func(c *Clip) { c.PlaybackVersion = "" }, nil},
		{"og rendition", func(c *Clip) {
			c.Rendition = &Rendition{Name: "720p", Width: 1280, Height: 720, Version: "r2"}
		}, &Video{URL: origin + "/api/v1/clips/c1/media/renditions/720p?v=r2", Type: "video/mp4", Width: 1280, Height: 720}},
	}
	for _, tc := range cases {
		c := base()
		tc.edit(c)
		got := VideoOf(c, origin)
		if (got == nil) != (tc.want == nil) || got != nil && *got != *tc.want {
			t.Errorf("%s: VideoOf = %+v, want %+v", tc.name, got, tc.want)
		}
	}
}

func TestHead(t *testing.T) {
	c := &Clip{
		ID: "c1", Title: `Ace "clutch" <3 & more > '&amp;'`, AuthorUsername: "zek",
		Game: &Game{Slug: "counter-strike-2", Name: "Counter-Strike 2"}, GameText: "ignored",
		MediaKind: "video", Width: 1920, Height: 1080, ThumbVersion: "thumb",
		Rendition: &Rendition{Name: "720p", Width: 1280, Version: "r"},
	}
	poster := origin + "/api/v1/clips/c1/media/thumbnail?v=thumb"
	video := origin + "/api/v1/clips/c1/media/renditions/720p?v=r"
	want := strings.Join([]string{
		`<title>Ace &quot;clutch&quot; &lt;3 &amp; more &gt; '&amp;amp;' | Funkbild</title>`,
		`<link rel="alternate" type="application/json+oembed" href="https://funkbild.example/api/v1/oembed?url=https%3A%2F%2Ffunkbild.example%2Fgames%2Fcounter-strike-2%2Fclips%2Fc1" />`,
		`<meta name="theme-color" content="#968ff7" />`,
		`<meta property="og:site_name" content="zek on Funkbild" />`,
		`<meta property="og:type" content="video.other" />`,
		`<meta property="og:url" content="https://funkbild.example/games/counter-strike-2/clips/c1" />`,
		`<meta property="og:title" content="Ace &quot;clutch&quot; &lt;3 &amp; more &gt; '&amp;amp;'" />`,
		`<meta property="og:image" content="` + poster + `" />`,
		`<meta property="og:video" content="` + video + `" />`,
		`<meta property="og:video:url" content="` + video + `" />`,
		`<meta property="og:video:secure_url" content="` + video + `" />`,
		`<meta property="og:video:type" content="video/mp4" />`,
		`<meta property="og:video:width" content="1280" />`,
		`<meta name="twitter:card" content="summary_large_image" />`,
		`<meta name="twitter:title" content="Ace &quot;clutch&quot; &lt;3 &amp; more &gt; '&amp;amp;'" />`,
		`<meta name="twitter:image" content="` + poster + `" />`,
	}, "\n    ")
	if got := string(AppendHead(nil, c, origin)); got != want {
		t.Errorf("Head:\n%s\nwant:\n%s", got, want)
	}

	// An image without a thumbnail, no game, plain http: website, summary,
	// no media tags, uncategorised permalink, free-text game accent.
	img := &Clip{ID: "c2", Title: "shot", AuthorUsername: "a b", GameText: "Elden Ring", MediaKind: "image",
		PlaybackVersion: "s", PlaybackContentType: "video/mp4", PlaybackCodecs: "avc1.42c01e"}
	want = strings.Join([]string{
		`<title>shot | Funkbild</title>`,
		`<link rel="alternate" type="application/json+oembed" href="http://h/api/v1/oembed?url=http%3A%2F%2Fh%2Fgames%2Funcategorised%2Fclips%2Fc2" />`,
		`<meta name="theme-color" content="#aba300" />`,
		`<meta property="og:site_name" content="a b on Funkbild" />`,
		`<meta property="og:type" content="website" />`,
		`<meta property="og:url" content="http://h/games/uncategorised/clips/c2" />`,
		`<meta property="og:title" content="shot" />`,
		`<meta name="twitter:card" content="summary" />`,
		`<meta name="twitter:title" content="shot" />`,
	}, "\n    ")
	if got := string(AppendHead(nil, img, "http://h")); got != want {
		t.Errorf("Head (image):\n%s\nwant:\n%s", got, want)
	}

	// A plain-http video has no secure_url.
	img.MediaKind = "video"
	if got := string(AppendHead(nil, img, "http://h")); !strings.Contains(got, `og:video:url`) || strings.Contains(got, "secure_url") {
		t.Errorf("Head (http video) = %s", got)
	}
}
