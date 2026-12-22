package mediaapi

import (
	"encoding/base64"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/elster-works/funkbild/server/internal/storage"
	"github.com/elster-works/funkbild/server/internal/testutil"
)

func TestImageAssets(t *testing.T) {
	f := newFixture(t, true)
	const userID = "0b8f8f4e-3a52-4f43-9d7c-6d2a5d1e4f10"
	const version = "0123456789abcdef0123456789abcdef"
	userKey, err := storage.VersionedAssetKey(userID, storage.AssetAvatar, version)
	testutil.NoError(t, err)
	gameKey, _ := storage.VersionedAssetKey(userID, storage.AssetHero, version)
	bannerKey, _ := storage.VersionedAssetKey(userID, storage.AssetBanner, version)
	body := []byte("RIFF webp bytes")
	f.put(f.storage.Assets, userKey, body)
	f.put(f.storage.Assets, gameKey, body)
	f.put(f.storage.Assets, bannerKey, body)
	info, err := f.storage.Assets.Stat(userKey)
	testutil.NoError(t, err)
	etag := `"` + base64.RawURLEncoding.EncodeToString(
		[]byte(userKey+":"+strconv.Itoa(len(body))+":"+strconv.FormatInt(info.ModTime.UnixMilli(), 10))) + `"`

	var res *testutil.Response
	n := f.statements(func() { res = f.Client.Get("/api/v1/assets/users/" + userKey + "?v=abc") })
	if n != 0 {
		t.Errorf("user asset ran %d statements", n)
	}
	expect(t, res, 200, "getUserAsset")
	if string(res.Body) != string(body) {
		t.Errorf("asset body %q", res.Body)
	}
	header(t, res, "Content-Type", "image/webp")
	header(t, res, "Content-Length", strconv.Itoa(len(body)))
	header(t, res, "Cache-Control", "public, max-age=31536000, immutable")
	header(t, res, "ETag", etag)
	header(t, res, "Last-Modified", info.ModTime.UTC().Format(http.TimeFormat))
	noHeader(t, res, "Accept-Ranges")
	header(t, expect(t, f.Client.Do("HEAD", "/api/v1/assets/users/"+userKey, nil), 200, "getUserAsset"),
		"Content-Length", strconv.Itoa(len(body)))
	expect(t, f.Client.Get("/api/v1/assets/users/"+bannerKey), 200, "getUserAsset")

	for _, inm := range []string{etag, "W/" + etag, "*", `"x", ` + etag} {
		res := expect(t, f.Client.Get("/api/v1/assets/users/"+userKey, "If-None-Match", inm), 304, "getUserAsset")
		header(t, res, "ETag", etag)
		header(t, res, "Cache-Control", "public, max-age=31536000, immutable")
		if res.Header.Get("Last-Modified") == "" {
			t.Error("304 without Last-Modified")
		}
	}
	expect(t, f.Client.Get("/api/v1/assets/users/"+userKey, "If-None-Match", `"stale"`), 200, "getUserAsset")
	// No Range support.
	if res := expect(t, f.Client.Get("/api/v1/assets/users/"+userKey, "Range", "bytes=0-1"), 200, "getUserAsset"); len(res.Body) != len(body) {
		t.Error("asset honoured Range")
	}

	res = expect(t, f.Client.Get("/api/v1/assets/games/"+gameKey), 200, "getGameAsset")
	header(t, res, "Content-Type", "image/webp")
	header(t, res, "Cache-Control", "public, max-age=31536000, immutable")
	gameETag := res.Header.Get("ETag")
	expect(t, f.Client.Get("/api/v1/assets/games/"+gameKey, "If-None-Match", gameETag), 304, "getGameAsset")

	missingKey, _ := storage.VersionedAssetKey(userID, storage.AssetBanner, "ffffffffffffffffffffffffffffffff")
	shard := userKey[:6]
	for _, bad := range []string{
		gameKey,                  // a game role on the user route
		missingKey,               // well-formed, no file
		strings.ToUpper(userKey), // matches, but the file is lower case
		strings.TrimSuffix(userKey, ".webp") + ".png",        // wrong extension
		shard + userID + "/avatar-" + version[:31] + ".webp", // short version
		shard + userID + "/avatar-" + version + "0.webp",     // long version
		shard + "not-a-uuid-000000000000000000000000/avatar-" + version + ".webp",
		"zz/zz/" + userID + "/avatar-" + version + ".webp",
		shard + userID + "/avatar-" + strings.Repeat("g", 32) + ".webp",
		shard + userID + "/x/avatar-" + version + ".webp",
		"avatar.webp",
	} {
		expect(t, f.Client.Get("/api/v1/assets/users/"+bad), 404, "getUserAsset")
	}
	expect(t, f.Client.Get("/api/v1/assets/games/"+userKey), 404, "getGameAsset")
	expect(t, f.Client.Get("/api/v1/assets/users/"+missingKey, "If-None-Match", "*"), 404, "getUserAsset")
	// Upper-case hex matches the pattern; on a case-sensitive filesystem the
	// object is simply not there.
	if !storage.IsUserAssetKey(strings.ToUpper(userKey[:42])+userKey[42:]) ||
		!storage.IsUserAssetKey(strings.ToUpper(userKey)) {
		t.Error("key match is not case-insensitive")
	}
}
