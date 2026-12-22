package meapi_test

import (
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"os"
	"testing"
	"time"

	"github.com/elster-works/funkbild/server/internal/media"
	"github.com/elster-works/funkbild/server/internal/media/mediatest"
	"github.com/elster-works/funkbild/server/internal/spectest"
	"github.com/elster-works/funkbild/server/internal/storage"
	"github.com/elster-works/funkbild/server/internal/testutil"
	"github.com/elster-works/funkbild/server/internal/users"
)

// storedImage reads the header of a stored asset.
func (f *fixture) storedImage(key string) media.ImageHeader {
	f.T.Helper()
	path, err := f.storage.Assets.LocalPath(key)
	if err != nil {
		f.T.Fatalf("stored asset %s: %v", key, err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		f.T.Fatal(err)
	}
	header, ok := media.ParseImageBytes(data)
	if !ok {
		f.T.Fatalf("stored asset %s is not an image", key)
	}
	return header
}

func TestPutMyAvatar(t *testing.T) {
	testutil.RequireTool(t, "ffmpeg")
	f := newFixture(t, nil)
	user, client := f.NewUser(testutil.UserOptions{})

	res := spectest.Check(t, client.Do("PUT", "/api/v1/me/avatar", mediatest.PNG(t, 64, 40), "Content-Type", "image/png").Expect(t, 200), "putMyAvatar")
	first := testutil.ReadJSON[users.Public](t, res)
	if first.ID != user.ID || first.Image == nil {
		t.Fatalf("response: %s", res.Body)
	}
	firstKey := assetKey(t, *first.Image)
	if header := f.storedImage(firstKey); header.ContentType != media.ContentTypeWebP || header.Width != 512 || header.Height != 512 {
		t.Fatalf("stored avatar: %+v", header)
	}
	// The reservation was adopted: nothing queued for the live object.
	if f.pendingDeletion(storage.NamespaceAssets, firstKey) {
		t.Fatal("live avatar queued for deletion")
	}

	res = spectest.Check(t, client.Do("PUT", "/api/v1/me/avatar", mediatest.JPEG(t, 30, 30), "Content-Type", "image/jpeg").Expect(t, 200), "putMyAvatar")
	second := testutil.ReadJSON[users.Public](t, res)
	secondKey := assetKey(t, *second.Image)
	if secondKey == firstKey || !time.Time(second.UpdatedAt).After(time.Time(first.UpdatedAt)) {
		t.Fatalf("second upload did not replace the first: %s", res.Body)
	}
	if !f.pendingDeletion(storage.NamespaceAssets, firstKey) {
		t.Fatal("replaced avatar not queued for deletion")
	}
	if f.pendingDeletion(storage.NamespaceAssets, secondKey) {
		t.Fatal("new avatar queued for deletion")
	}

	spectest.Check(t, client.Do("DELETE", "/api/v1/me/avatar", nil).Expect(t, 204), "deleteMyAvatar")
	if n := f.Count(`select count(*) from "user" where id = $1 and image is null`, user.ID); n != 1 {
		t.Fatal("avatar not cleared")
	}
	if !f.pendingDeletion(storage.NamespaceAssets, secondKey) {
		t.Fatal("removed avatar not queued for deletion")
	}
	// Removing an absent avatar is fine.
	spectest.Check(t, client.Do("DELETE", "/api/v1/me/avatar", nil).Expect(t, 204), "deleteMyAvatar")
	spectest.Check(t, f.Client.Do("DELETE", "/api/v1/me/avatar", nil).Expect(t, 401), "deleteMyAvatar")
	_, disabled := f.NewUser(testutil.UserOptions{Status: "disabled"})
	spectest.Check(t, disabled.Do("DELETE", "/api/v1/me/avatar", nil).Expect(t, 403), "deleteMyAvatar")
}

func TestPutMyBanner(t *testing.T) {
	testutil.RequireTool(t, "ffmpeg")
	f := newFixture(t, nil)
	user, client := f.NewUser(testutil.UserOptions{})

	res := spectest.Check(t, client.Do("PUT", "/api/v1/me/banner", mediatest.JPEG(t, 120, 30), "Content-Type", "image/jpeg").Expect(t, 200), "putMyBanner")
	got := testutil.ReadJSON[users.Public](t, res)
	if got.Banner == nil || got.Image != nil {
		t.Fatalf("response: %s", res.Body)
	}
	key := assetKey(t, *got.Banner)
	if header := f.storedImage(key); header.Width != 1500 || header.Height != 375 {
		t.Fatalf("stored banner: %+v", header)
	}

	spectest.Check(t, client.Do("DELETE", "/api/v1/me/banner", nil).Expect(t, 204), "deleteMyBanner")
	if n := f.Count(`select count(*) from "user" where id = $1 and banner is null`, user.ID); n != 1 {
		t.Fatal("banner not cleared")
	}
	if !f.pendingDeletion(storage.NamespaceAssets, key) {
		t.Fatal("removed banner not queued for deletion")
	}
	spectest.Check(t, f.Client.Do("DELETE", "/api/v1/me/banner", nil).Expect(t, 401), "deleteMyBanner")
	_, disabled := f.NewUser(testutil.UserOptions{Status: "disabled"})
	spectest.Check(t, disabled.Do("DELETE", "/api/v1/me/banner", nil).Expect(t, 403), "deleteMyBanner")
}

// hugePNG is a PNG whose header declares more pixels than any asset may
// have; no decoder ever sees it.
func hugePNG() []byte {
	var buf bytes.Buffer
	buf.Write([]byte("\x89PNG\r\n\x1a\n"))
	ihdr := make([]byte, 13)
	binary.BigEndian.PutUint32(ihdr[0:], 6000)
	binary.BigEndian.PutUint32(ihdr[4:], 5000)
	ihdr[8], ihdr[9] = 8, 6
	chunk := func(kind string, data []byte) {
		binary.Write(&buf, binary.BigEndian, uint32(len(data))) //nolint:errcheck
		buf.WriteString(kind)
		buf.Write(data)
		binary.Write(&buf, binary.BigEndian, crc32.ChecksumIEEE(append([]byte(kind), data...))) //nolint:errcheck
	}
	chunk("IHDR", ihdr)
	chunk("IDAT", []byte{0, 0, 0, 0})
	chunk("IEND", nil)
	return buf.Bytes()
}

func TestPutUserAssetErrors(t *testing.T) {
	testutil.RequireTool(t, "ffmpeg")
	f := newFixture(t, map[string]string{"FUNKBILD_UPLOAD_BANNER_MAX_BYTES": "2048"})
	user, client := f.NewUser(testutil.UserOptions{})
	valid := mediatest.PNG(t, 16, 16)
	corrupt := append([]byte{}, valid[:len(valid)/2]...)

	cases := []struct {
		name, op, path, contentType string
		body                        []byte
		status                      int
		code                        string
	}{
		{"avatar over the default limit", "putMyAvatar", "/api/v1/me/avatar", "image/png", make([]byte, 5<<20+1), 413, "payload_too_large"},
		{"banner over a configured limit", "putMyBanner", "/api/v1/me/banner", "image/png", make([]byte, 2049), 413, "payload_too_large"},
		{"empty", "putMyAvatar", "/api/v1/me/avatar", "image/png", []byte{}, 400, "empty_image"},
		{"empty beats type", "putMyBanner", "/api/v1/me/banner", "text/plain", []byte{}, 400, "empty_image"},
		{"unsupported type", "putMyAvatar", "/api/v1/me/avatar", "image/gif", valid, 415, "unsupported_media_type"},
		{"no type", "putMyBanner", "/api/v1/me/banner", "", valid, 415, "unsupported_media_type"},
		{"type mismatch", "putMyAvatar", "/api/v1/me/avatar", "image/jpeg", valid, 400, "invalid_image"},
		{"not an image", "putMyAvatar", "/api/v1/me/avatar", "image/webp", []byte("definitely not a webp"), 400, "invalid_image"},
		{"too many pixels", "putMyAvatar", "/api/v1/me/avatar", "image/png", hugePNG(), 400, "image_dimensions_too_large"},
		{"undecodable", "putMyBanner", "/api/v1/me/banner", "image/png", corrupt, 400, "invalid_image"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			headers := []string{}
			if tc.contentType != "" {
				headers = append(headers, "Content-Type", tc.contentType)
			}
			res := spectest.Check(t, client.Do("PUT", tc.path, tc.body, headers...).Expect(t, tc.status), tc.op)
			if res.ErrorCode() != tc.code {
				t.Fatalf("code %q, want %q: %s", res.ErrorCode(), tc.code, res.Body)
			}
		})
	}
	if n := f.Count(`select count(*) from "user" where id = $1 and image is null and banner is null`, user.ID); n != 1 {
		t.Fatal("a failed upload changed the user")
	}
	if n := f.Count(`select count(*) from storage_deletion`); n != 0 {
		t.Fatalf("%d deletion intents after rejected uploads", n)
	}

	spectest.Check(t, f.Client.Do("PUT", "/api/v1/me/avatar", valid, "Content-Type", "image/png").Expect(t, 401), "putMyAvatar")
	spectest.Check(t, f.Client.Do("PUT", "/api/v1/me/banner", valid, "Content-Type", "image/png").Expect(t, 401), "putMyBanner")
	_, disabled := f.NewUser(testutil.UserOptions{Status: "disabled"})
	spectest.Check(t, disabled.Do("PUT", "/api/v1/me/avatar", valid, "Content-Type", "image/png").Expect(t, 403), "putMyAvatar")
	spectest.Check(t, disabled.Do("PUT", "/api/v1/me/banner", valid, "Content-Type", "image/png").Expect(t, 403), "putMyBanner")
}
