package clips

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"strings"

	"github.com/zekurio/alloy/server/internal/httpx"
	"github.com/zekurio/alloy/server/internal/media"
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

// MediaCacheControl is the Cache-Control of clip media bytes. Access can
// change without the bytes changing, so caches may keep them but must
// revalidate every reuse, letting the route apply the current policy.
func MediaCacheControl(privacy string) string {
	if privacy == PrivacyPublic {
		return "public, no-cache, must-revalidate"
	}
	return "private, no-cache, must-revalidate"
}

// ThumbnailCacheControl is the Cache-Control of a thumbnail. Unlike other
// media it is shared-cacheable only while the clip is both public and ready,
// since the thumbnail route also serves owners their in-flight uploads.
func ThumbnailCacheControl(privacy, status string) string {
	if privacy == PrivacyPublic && status == StatusReady {
		return MediaCacheControl(PrivacyPublic)
	}
	return MediaCacheControl(PrivacyPrivate)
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
// (each run of other characters becomes "_") and the exact UTF-8 name.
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
	return `attachment; filename="` + ascii.String() + `"; filename*=UTF-8''` + httpx.EncodeURIComponent(filename)
}
