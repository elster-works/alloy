// Package linkpreview builds what link-preview crawlers read about a clip: the
// Open Graph, Twitter and oEmbed-discovery tags injected into a clip
// permalink page, and the provider line of the oEmbed document. It is pure:
// callers load the clip (as an anonymous visitor would see it) and pass it in.
//
// The clip.published webhook builds its thumbnail and video URLs with the
// same PosterURL and VideoOf, so crawlers and webhook receivers see the same
// v1 URLs.
package linkpreview

import (
	"net/url"
	"strconv"
	"strings"

	"github.com/elster-works/funkbild/server/internal/httpx"
)

// UncategorisedSlug is the game segment of the permalink of a clip without a
// linked game.
const UncategorisedSlug = "uncategorised"

// Clip is the part of a clip a link preview needs. Only clips an anonymous
// visitor may see (ready, public or unlisted, author not disabled) should
// ever be turned into one. Empty strings stand for SQL NULL.
type Clip struct {
	ID             string
	Title          string
	AuthorUsername string
	// Game is the linked game, or nil.
	Game *Game
	// GameText is the clip's free-text game name, used for the accent colour
	// when there is no linked game.
	GameText string
	// MediaKind is "video" or "image".
	MediaKind string
	// Width and Height are the clip's dimensions; 0 when unknown.
	Width               int
	Height              int
	ThumbVersion        string
	PlaybackVersion     string
	PlaybackContentType string
	PlaybackCodecs      string
	Rendition           *Rendition
}

// Game is the linked game of a clip.
type Game struct {
	Slug string
	Name string
}

// Rendition is the encoded tier selected for social embeds, if any.
type Rendition struct {
	Name    string
	Width   int
	Height  int
	Version string
}

// Video is the file a crawler should embed.
type Video struct {
	URL  string
	Type string
	// Width and Height are 0 when unknown.
	Width  int
	Height int
}

// Origin reduces a public server URL to scheme://host[:port]. Every absolute
// URL this package writes is that origin plus a path, so a path component in
// the configured URL is dropped.
func Origin(publicURL string) string {
	u, err := url.Parse(publicURL)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return strings.TrimSuffix(publicURL, "/")
	}
	return u.Scheme + "://" + u.Host
}

// Permalink is the canonical share URL of a clip: game-scoped, with the
// uncategorised group standing in for clips without a game.
func Permalink(c *Clip, origin string) string {
	slug := UncategorisedSlug
	if c.Game != nil {
		slug = c.Game.Slug
	}
	return origin + "/games/" + httpx.EncodeURIComponent(slug) + "/clips/" + httpx.EncodeURIComponent(c.ID)
}

// OEmbedURL is the oEmbed endpoint address for a permalink, as advertised by
// the discovery <link>.
func OEmbedURL(permalink, origin string) string {
	return origin + "/api/v1/oembed?url=" + httpx.EncodeFormValue(permalink)
}

// Provider is the small "username on Funkbild" line above an embed's title,
// linking to the uploader's profile. og:site_name and the oEmbed
// provider_name are the same string.
func Provider(username, origin string) (name, profileURL string) {
	return username + " on Funkbild", origin + "/u/" + httpx.EncodeURIComponent(username)
}

// PosterURL is the full thumbnail JPEG of a clip, or "" without one.
func PosterURL(c *Clip, origin string) string {
	if c.ThumbVersion == "" {
		return ""
	}
	return origin + "/api/v1/clips/" + c.ID + "/media/thumbnail?v=" + c.ThumbVersion
}

// VideoOf picks the file a social crawler should embed, or nil.
//
// Renditions win over the source: the og-flagged tier exists to power social
// embeds, and crawlers (Discord especially) give up on the multi-hundred-
// megabyte originals a capture card produces. The rendition embeds with
// whatever codec the ladder encoded; H.264 is the admin's ladder choice, not
// a constraint enforced here. The source is used only when it is already a
// verified broadly decodable file.
//
// It does not look at MediaKind; callers skip it for images.
func VideoOf(c *Clip, origin string) *Video {
	if r := c.Rendition; r != nil {
		return &Video{
			URL:    origin + "/api/v1/clips/" + c.ID + "/media/renditions/" + url.PathEscape(r.Name) + "?v=" + r.Version,
			Type:   "video/mp4",
			Width:  r.Width,
			Height: r.Height,
		}
	}

	embeddable := c.PlaybackContentType == "video/mp4" || c.PlaybackContentType == "video/webm"
	if c.PlaybackVersion == "" || !embeddable || !BroadlyDecodable(c.PlaybackCodecs) {
		return nil
	}
	return &Video{
		URL:    origin + "/api/v1/clips/" + c.ID + "/media/source?v=" + c.PlaybackVersion,
		Type:   c.PlaybackContentType,
		Width:  c.Width,
		Height: c.Height,
	}
}

// BroadlyDecodable reports whether an RFC 6381 codec list plays everywhere:
// 8-bit 4:2:0 H.264 video, optionally with AAC-LC audio.
func BroadlyDecodable(codecs string) bool {
	if codecs == "" {
		return false
	}
	for i, part := range strings.Split(codecs, ",") {
		part = strings.ToLower(strings.TrimSpace(part))
		if i == 0 {
			// The first byte after the dot is the profile: Baseline, Main or
			// High. The others (High 10, 4:2:2, 4:4:4) need decoders most
			// devices lack.
			if !strings.HasPrefix(part, "avc1.42") && !strings.HasPrefix(part, "avc1.4d") && !strings.HasPrefix(part, "avc1.64") {
				return false
			}
		} else if !strings.HasPrefix(part, "mp4a.40.") {
			return false
		}
	}
	return true
}

const tagSeparator = "\n    "

// AppendHead appends the tags that replace the default <head> metadata
// region of a clip permalink page. OpenGraph supplies the title and media;
// oEmbed supplies the uploader's profile link. No description tags are
// emitted.
func AppendHead(dst []byte, c *Clip, origin string) []byte {
	permalink := Permalink(c, origin)
	providerName, _ := Provider(c.AuthorUsername, origin)
	poster := PosterURL(c, origin)
	var video *Video
	if c.MediaKind == "video" {
		video = VideoOf(c, origin)
	}
	gameName := c.GameText
	if c.Game != nil {
		gameName = c.Game.Name
	}

	dst = append(dst, "<title>"...)
	dst = AppendHTMLEscaped(dst, c.Title)
	dst = append(dst, " | Funkbild</title>"...)
	dst = append(dst, tagSeparator+`<link rel="alternate" type="application/json+oembed" href="`...)
	dst = AppendHTMLEscaped(dst, OEmbedURL(permalink, origin))
	dst = append(dst, `" />`...)
	dst = metaName(dst, "theme-color", AccentColor(gameName))
	dst = metaProperty(dst, "og:site_name", providerName)
	if video != nil {
		dst = metaProperty(dst, "og:type", "video.other")
	} else {
		dst = metaProperty(dst, "og:type", "website")
	}
	dst = metaProperty(dst, "og:url", permalink)
	dst = metaProperty(dst, "og:title", c.Title)
	if poster != "" {
		dst = metaProperty(dst, "og:image", poster)
	}
	if video != nil {
		dst = metaProperty(dst, "og:video", video.URL)
		dst = metaProperty(dst, "og:video:url", video.URL)
		if strings.HasPrefix(video.URL, "https:") {
			dst = metaProperty(dst, "og:video:secure_url", video.URL)
		}
		dst = metaProperty(dst, "og:video:type", video.Type)
		if video.Width != 0 {
			dst = metaProperty(dst, "og:video:width", strconv.Itoa(video.Width))
		}
		if video.Height != 0 {
			dst = metaProperty(dst, "og:video:height", strconv.Itoa(video.Height))
		}
	}
	if poster != "" {
		dst = metaName(dst, "twitter:card", "summary_large_image")
	} else {
		dst = metaName(dst, "twitter:card", "summary")
	}
	dst = metaName(dst, "twitter:title", c.Title)
	if poster != "" {
		dst = metaName(dst, "twitter:image", poster)
	}
	return dst
}

func metaName(dst []byte, name, content string) []byte {
	dst = append(dst, tagSeparator+`<meta name="`...)
	dst = append(dst, name...)
	dst = append(dst, `" content="`...)
	dst = AppendHTMLEscaped(dst, content)
	return append(dst, `" />`...)
}

func metaProperty(dst []byte, property, content string) []byte {
	dst = append(dst, tagSeparator+`<meta property="`...)
	dst = append(dst, property...)
	dst = append(dst, `" content="`...)
	dst = AppendHTMLEscaped(dst, content)
	return append(dst, `" />`...)
}

// ClipIDFromPath returns the clip id of a permalink path
// (^/games/[^/]+/clips/([^/]+)/?$), verbatim and undecoded, or "". The game
// segment is not checked: any slug selects the same clip.
func ClipIDFromPath(path string) string {
	rest, ok := strings.CutPrefix(path, "/games/")
	if !ok {
		return ""
	}
	slash := strings.IndexByte(rest, '/')
	if slash <= 0 {
		return ""
	}
	rest, ok = strings.CutPrefix(rest[slash:], "/clips/")
	if !ok {
		return ""
	}
	rest = strings.TrimSuffix(rest, "/")
	if rest == "" || strings.IndexByte(rest, '/') >= 0 {
		return ""
	}
	return rest
}

// ClipIDFromPermalink resolves a full or origin-relative permalink to a clip
// id, or "". The value comes from an untrusted oEmbed caller, so a foreign
// origin must never resolve to one of our clips. Query and fragment are
// ignored.
func ClipIDFromPermalink(value, origin string) string {
	base, err := url.Parse(origin)
	if err != nil {
		return ""
	}
	ref, err := url.Parse(value)
	if err != nil {
		return ""
	}
	u := base.ResolveReference(ref)
	if base.Host == "" || originOf(u) != originOf(base) {
		return ""
	}
	return ClipIDFromPath(u.EscapedPath())
}

// originOf is a URL's origin as a browser serializes it: lowercase scheme and
// host, default port omitted, so https://x:443 and https://X are one origin.
func originOf(u *url.URL) string {
	scheme := strings.ToLower(u.Scheme)
	host := strings.ToLower(u.Hostname())
	port := u.Port()
	if (scheme == "http" && port == "80") || (scheme == "https" && port == "443") {
		port = ""
	}
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	if port != "" {
		host += ":" + port
	}
	return scheme + "://" + host
}
