package clips

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"strings"

	"github.com/elster-works/funkbild/server/internal/httpx"
	"github.com/elster-works/funkbild/server/internal/media"
)

// AssetVersion is the cache-busting version of a clip asset URL: the first
// 16 hex digits of the SHA-256 of its storage key. Published assets live
// under run-scoped keys, so a key change is exactly a byte change and the
// version never has to read the object.
func AssetVersion(key string) string {
	v := assetVersion([]byte(key))
	return string(v[:])
}

// assetVersion is AssetVersion on raw bytes, without allocating.
func assetVersion(key []byte) [16]byte {
	sum := sha256.Sum256(key)
	var out [16]byte
	hex.Encode(out[:], sum[:8])
	return out
}

// Cache-Control values of clip media. Revalidating responses let the route
// apply the current access policy on every reuse. Fresh ones are sent only
// for a URL whose v names the current bytes of a ready, non-private clip by
// an active author: a browser may then reuse them for max-age without asking,
// even after a later privacy change or deletion, while shared caches
// (s-maxage=0, or private) still revalidate.
const (
	CacheRevalidatePublic  = "public, no-cache, must-revalidate"
	CacheRevalidatePrivate = "private, no-cache, must-revalidate"
	cacheVideoPublic       = "public, max-age=3600, s-maxage=0, immutable"
	cacheVideoPrivate      = "private, max-age=3600, immutable"
	cacheThumbPublic       = "public, max-age=86400, s-maxage=0, immutable"
	cacheThumbPrivate      = "private, max-age=86400, immutable"
)

// MediaCacheControl is the revalidating Cache-Control of clip media bytes:
// shared-cacheable only for a public clip whose author is not disabled.
func MediaCacheControl(s Subject) string {
	if s.Privacy == PrivacyPublic && !s.AuthorDisabled {
		return CacheRevalidatePublic
	}
	return CacheRevalidatePrivate
}

// VideoCacheControl is the Cache-Control of playback bytes (source or a
// rendition) stored under key, requested with version token requested.
func VideoCacheControl(s Subject, requested, key string) string {
	if !freshCacheable(s, requested, key) {
		return MediaCacheControl(s)
	}
	if s.Privacy == PrivacyPublic {
		return cacheVideoPublic
	}
	return cacheVideoPrivate
}

// ThumbnailCacheControl is the Cache-Control of a thumbnail whose poster is
// stored under thumbKey. The thumbnail route also serves owners their
// in-flight uploads, so it is shared-cacheable only while the clip is ready.
// requested matches against the poster's version (Clip.thumbVersion), which
// clients send for every width.
func ThumbnailCacheControl(s Subject, requested, thumbKey string) string {
	if freshCacheable(s, requested, thumbKey) {
		if s.Privacy == PrivacyPublic {
			return cacheThumbPublic
		}
		return cacheThumbPrivate
	}
	if s.Status != StatusReady {
		return CacheRevalidatePrivate
	}
	return MediaCacheControl(s)
}

// freshCacheable reports whether requested is the current version of key on
// a ready, non-private clip by an active author.
func freshCacheable(s Subject, requested, key string) bool {
	if len(requested) != 16 || s.Status != StatusReady || s.Privacy == PrivacyPrivate || s.AuthorDisabled {
		return false
	}
	v := assetVersion([]byte(key))
	return string(v[:]) == requested
}

// ThumbnailETag is the validator for a served thumbnail object key.
func ThumbnailETag(key string) string {
	return `"thumb1-` + AssetVersion(key) + `"`
}

// Asset is a stored object to serve: its storage key and content type.
type Asset struct {
	Key         string
	ContentType string
}

// ETag returns the validator for this asset under prefix: "src", "rnd",
// "orig" or "wfm".
func (a Asset) ETag(prefix string) string {
	return `"` + prefix + "-" + AssetVersion(a.Key) + `"`
}

// playbackAsset is the default playback file: the derived trim cut shadows
// the stored source, so trimmed-away footage never serves from a public
// endpoint.
func playbackAsset(sourceKey, sourceContentType, cutKey *string) (Asset, bool) {
	if cutKey != nil {
		return Asset{Key: *cutKey, ContentType: "video/mp4"}, true
	}
	if sourceKey != nil && sourceContentType != nil && *sourceContentType != "" {
		return Asset{Key: *sourceKey, ContentType: *sourceContentType}, true
	}
	return Asset{}, false
}

var filenameUnsafe = strings.NewReplacer(
	"/", "-", `\`, "-", "?", "-", "%", "-", "*", "-", ":", "-", "|", "-", `"`, "-", "<", "-", ">", "-",
)

// DownloadFilename is the attachment name of a clip download: its trimmed
// title with path and shell metacharacters replaced (or its id when that
// leaves nothing), plus an extension for the source content type.
func DownloadFilename(clipID, title string, sourceContentType *string) string {
	base := filenameUnsafe.Replace(strings.TrimSpace(title))
	if base == "" {
		base = clipID
	}
	if sourceContentType == nil {
		return base + ".bin"
	}
	return base + cmp.Or(media.SourceExtension(*sourceContentType), ".bin")
}

// ContentDisposition builds an attachment header with an ASCII fallback name
// (each run of other characters becomes "_") and the exact UTF-8 name in RFC
// 8187 encoding.
func ContentDisposition(filename string) string {
	var ascii strings.Builder
	inRun := false
	for i := 0; i < len(filename); i++ {
		b := filename[i]
		if b >= 'A' && b <= 'Z' || b >= 'a' && b <= 'z' || b >= '0' && b <= '9' || b == '.' || b == '_' || b == '-' {
			ascii.WriteByte(b)
			inRun = false
			continue
		}
		if !inRun {
			ascii.WriteByte('_')
			inRun = true
		}
	}
	return `attachment; filename="` + ascii.String() + `"; filename*=UTF-8''` + httpx.EncodeExtValue(filename)
}
