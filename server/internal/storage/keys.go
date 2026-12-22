package storage

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/elster-works/funkbild/server/internal/httpx"
	"github.com/elster-works/funkbild/server/internal/media"
)

// Namespace names one of the three physical object stores. The values are
// stored in storage_deletion.namespace.
type Namespace string

const (
	NamespaceClips      Namespace = "clips"
	NamespaceThumbnails Namespace = "thumbnails"
	NamespaceAssets     Namespace = "assets"
)

func (n Namespace) valid() bool {
	switch n {
	case NamespaceClips, NamespaceThumbnails, NamespaceAssets:
		return true
	}
	return false
}

// Public path prefixes of user and game artwork. user.image, user.banner and
// the game.*_url columns hold <prefix><key>?v=<version> for objects Funkbild
// stores itself; anything else there is an external URL.
const (
	UserAssetPathPrefix = "/api/v1/assets/users/"
	GameAssetPathPrefix = "/api/v1/assets/games/"
)

// Uploaded artwork URLs change with each update to bust caches.
func assetURL(prefix, key string, updatedAt time.Time) string {
	return prefix + key + "?v=" + strconv.FormatInt(updatedAt.UnixMilli(), 36)
}

// UserAssetURL is the public path stored for a user asset.
func UserAssetURL(key string, updatedAt time.Time) string {
	return assetURL(UserAssetPathPrefix, key, updatedAt)
}

// GameAssetURL is the public path stored for game artwork.
func GameAssetURL(key string, updatedAt time.Time) string {
	return assetURL(GameAssetPathPrefix, key, updatedAt)
}

// AssetRole is the role of a user or game image asset.
type AssetRole string

const (
	AssetAvatar AssetRole = "avatar"
	AssetBanner AssetRole = "banner"
	AssetHero   AssetRole = "hero"
	AssetGrid   AssetRole = "grid"
	AssetLogo   AssetRole = "logo"
	AssetIcon   AssetRole = "icon"
)

// shardedDir spreads ids over two levels of directories by the first four
// hex digits: aa/bb/<id>.
func shardedDir(id string) string {
	hex := strings.ReplaceAll(id, "-", "")
	aa, bb := sliceClamp(hex, 0, 2), sliceClamp(hex, 2, 4)
	return aa + "/" + bb + "/" + id
}

func sliceClamp(s string, from, to int) string {
	from, to = min(from, len(s)), min(to, len(s))
	return s[from:to]
}

// ClipAssetDir is the folder of every object of one clip. Keys are relative
// to the clip store's root, which already means "clips", so there is no
// clips/ prefix.
func ClipAssetDir(clipID string) string {
	return shardedDir(clipID)
}

// Published assets belong to one encode run or upload attempt. A stale
// worker must never overwrite or delete the next worker's files.

// RunScopedSourceKey is the key a run publishes a clip's source under.
func RunScopedSourceKey(clipID, runID string) string {
	return ClipAssetDir(clipID) + "/source-" + runKeyStamp(runID)
}

// RunScopedThumbKey is the key a run publishes a clip's poster under.
func RunScopedThumbKey(clipID, runID string) string {
	return ClipAssetDir(clipID) + "/thumb-" + runKeyStamp(runID) + ".jpg"
}

// RunScopedCutKey is the key a run publishes a clip's exact cut under.
func RunScopedCutKey(clipID, runID string) string {
	return ClipAssetDir(clipID) + "/cut-" + runKeyStamp(runID) + ".mp4"
}

// RunScopedWaveformKey is the key a run publishes a clip's waveform audio
// under.
func RunScopedWaveformKey(clipID, runID string) string {
	return ClipAssetDir(clipID) + "/waveform-" + runKeyStamp(runID) + ".m4a"
}

// RunScopedRenditionKey is the key a run publishes one rendition under.
func RunScopedRenditionKey(clipID, runID, name string) string {
	return ClipAssetDir(clipID) + "/rendition-" + name + "-" + runKeyStamp(runID) + ".mp4"
}

func runKeyStamp(runID string) string {
	stamp := strings.ReplaceAll(runID, "-", "")
	return stamp[:min(12, len(stamp))]
}

// VersionedAssetKey is the key of one version of a user or game asset:
// aa/bb/<id>/<role>-<32 hex>.webp. User and game assets share the assets
// root; which one a key belongs to lives in the URL prefix and the serving
// route, not in the key, and the key checks of the upload and admin routes
// assume exactly this bare shape.
func VersionedAssetKey(id string, role AssetRole, versionID string) (string, error) {
	version := strings.ToLower(strings.ReplaceAll(versionID, "-", ""))
	if !isHex(version, 32) {
		return "", errors.New("asset version must be a UUID")
	}
	return AssetRoleKeyBase(id, role) + "-" + version + ".webp", nil
}

// AssetRoleKeyBase is the key prefix shared by every version of one user or
// game asset role.
func AssetRoleKeyBase(id string, role AssetRole) string {
	return shardedDir(id) + "/" + string(role)
}

// IsUserAssetKey and IsGameAssetKey restrict each serving route to its own
// artwork roles even though both use the same physical asset store.
func IsUserAssetKey(key string) bool {
	return validAssetKey(key, AssetAvatar, AssetBanner)
}

func IsGameAssetKey(key string) bool {
	return validAssetKey(key, AssetHero, AssetGrid, AssetLogo, AssetIcon)
}

// Match aa/bb/<uuid>/<role>-<32 hex>.webp case-insensitively without
// allocating or running a regular expression on every image request.
func validAssetKey(key string, roles ...AssetRole) bool {
	const dirLen = 2 + 1 + 2 + 1 + 36 + 1
	if len(key) <= dirLen || key[2] != '/' || key[5] != '/' || key[42] != '/' ||
		!isHex(key[:2], 2) || !isHex(key[3:5], 2) || !httpx.IsUUID(key[6:42]) {
		return false
	}
	role, suffix, ok := strings.Cut(key[dirLen:], "-")
	if !ok || len(suffix) != 32+5 || !isHex(suffix[:32], 32) || !strings.EqualFold(suffix[32:], ".webp") {
		return false
	}
	for _, candidate := range roles {
		if len(role) == len(candidate) && strings.EqualFold(role, string(candidate)) {
			return true
		}
	}
	return false
}

func isHex(s string, n int) bool {
	if len(s) != n {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') && (c < 'A' || c > 'F') {
			return false
		}
	}
	return true
}

// ThumbnailVariantBase returns the thumbnail a variant key was made from, or
// false for any other key.
func ThumbnailVariantBase(key string) (string, bool) {
	rest, ok := strings.CutSuffix(key, ".webp")
	if !ok {
		return "", false
	}
	i := strings.LastIndex(rest, ".w")
	if i < 0 {
		return "", false
	}
	digits := rest[i+2:]
	if _, ok := media.ParseThumbnailWidth(digits); !ok {
		return "", false
	}
	return key[:i], true
}

// ThumbnailVariantKeys lists a thumbnail's variant keys; none for a key that
// is itself a variant.
func ThumbnailVariantKeys(thumbKey string) []string {
	if _, ok := ThumbnailVariantBase(thumbKey); ok {
		return nil
	}
	keys := make([]string, 0, len(media.ThumbnailWidths))
	for _, width := range media.ThumbnailWidths {
		keys = append(keys, media.ThumbnailVariantKey(thumbKey, width))
	}
	return keys
}

// ClipKeyNamespace tells which store a clip-owned key lives in, so a deletion
// intent targets the same physical store as normal clip IO: thumb-*.jpg (and
// its resized variants, which live beside it) in thumbnails, everything else
// in clips.
func ClipKeyNamespace(key string) Namespace {
	thumbKey := key
	if base, ok := ThumbnailVariantBase(key); ok {
		thumbKey = base
	}
	filename := strings.ToLower(thumbKey[strings.LastIndex(thumbKey, "/")+1:])
	if strings.HasPrefix(filename, "thumb-") && strings.HasSuffix(filename, ".jpg") {
		return NamespaceThumbnails
	}
	return NamespaceClips
}

// ErrInvalidKey is returned for a key that is not one canonical relative
// object key.
var ErrInvalidKey = errors.New("invalid storage key")

// ValidateKey requires one canonical, relative object key. Rejecting aliases
// such as a/../b matters because namespace+key is the identity that
// deduplicates deletion intents.
func ValidateKey(key string) error {
	if n := utf8.RuneCountInString(key); n == 0 || n > 2048 {
		return fmt.Errorf("%w: must be between 1 and 2048 characters", ErrInvalidKey)
	}
	if strings.ContainsAny(key, "\\\x00?#") {
		return fmt.Errorf("%w: must use safe forward-slash segments", ErrInvalidKey)
	}
	for segment := range strings.SplitSeq(key, "/") {
		if segment == "" || segment == "." || segment == ".." {
			return fmt.Errorf("%w: must be a canonical relative path", ErrInvalidKey)
		}
	}
	return nil
}

// clipKeyClipID attributes a single-file clip object to its sharded clip
// folder: aa/bb/<uuid>/<file>, where aa/bb match the id.
func clipKeyClipID(key string) (string, bool) {
	parts := strings.Split(key, "/")
	if len(parts) != 4 || parts[3] == "" {
		return "", false
	}
	id := strings.ToLower(parts[2])
	if !httpx.IsUUID(id) {
		return "", false
	}
	dir := strings.ToLower(parts[0] + "/" + parts[1] + "/" + parts[2])
	if ClipAssetDir(id) != dir {
		return "", false
	}
	return id, true
}
