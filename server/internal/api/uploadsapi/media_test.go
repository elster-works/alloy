package uploadsapi

import (
	"bytes"
	"context"
	"crypto/sha256"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/elster-works/funkbild/server/internal/clips"
	"github.com/elster-works/funkbild/server/internal/config"
	"github.com/elster-works/funkbild/server/internal/httpx"
	"github.com/elster-works/funkbild/server/internal/media"
	"github.com/elster-works/funkbild/server/internal/media/mediatest"
	"github.com/elster-works/funkbild/server/internal/spectest"
	"github.com/elster-works/funkbild/server/internal/storage"
	"github.com/elster-works/funkbild/server/internal/testutil"
	"github.com/elster-works/funkbild/server/internal/uploads"
)

// storeSource puts a file into the clips store under the clip's folder and
// returns its key.
func (f *fixture) storeSource(clipID, name string, data io.Reader) string {
	f.T.Helper()
	key := storage.ClipAssetDir(clipID) + "/" + name
	if _, err := f.storage.Clips.Put(key, data); err != nil {
		f.T.Fatal(err)
	}
	return key
}

func TestSetClipPoster(t *testing.T) {
	t.Parallel()
	f := setup(t)
	ctx := context.Background()
	alice, c := f.NewUser(testutil.UserOptions{})
	_, bob := f.NewUser(testutil.UserOptions{})
	_, admin := f.NewUser(testutil.UserOptions{Role: "admin"})
	mp4 := makeMP4(t, t.TempDir(), 2)

	id := f.readyClip(alice.ID, "video", "placeholder", "video/mp4", new(int32(2000)))
	file, err := os.Open(mp4)
	testutil.NoError(t, err)
	key := f.storeSource(id, "source-abc.mp4", file)
	file.Close()
	// A previous thumbnail, which the pick replaces.
	oldThumb := storage.ClipAssetDir(id) + "/thumb-old.jpg"
	if _, err := f.storage.Thumbnails.Put(oldThumb, strings.NewReader("old")); err != nil {
		t.Fatal(err)
	}
	f.Exec(`update clip set source_key = $2, thumb_key = $3, trim_start_ms = 500, trim_end_ms = 1500 where id = $1`, id, key, oldThumb)

	poster := func(client *testutil.Client, clipID string, body any) *testutil.Response {
		return client.Do("POST", "/api/v1/clips/"+clipID+"/poster", body)
	}
	check := checkOperation(t, "setClipPoster")

	check(poster(f.Client, id, map[string]any{"timeMs": 0}), http.StatusUnauthorized, "")
	check(poster(bob, id, map[string]any{"timeMs": 0}), http.StatusForbidden, "forbidden")
	check(poster(c, "00000000-0000-4000-8000-000000000000", map[string]any{"timeMs": 0}), http.StatusNotFound, "")
	check(poster(c, id, map[string]any{"timeMs": -1}), http.StatusBadRequest, "validation_failed")
	check(poster(c, id, map[string]any{}), http.StatusBadRequest, "validation_failed")

	res := check(poster(c, id, map[string]any{"timeMs": 99999}), http.StatusOK, "")
	clip := testutil.ReadJSON[clipJSON](t, res)
	if clip.ThumbVersion == nil || clip.ThumbBlurHash == nil {
		t.Fatalf("clip = %s", res.Body)
	}
	var thumbKey string
	var thumbTime int
	testutil.NoError(t, f.Pool.QueryRow(ctx, `select thumb_key, thumb_time_ms from clip where id = $1`, id).Scan(&thumbKey, &thumbTime))
	// Clamped into the trim range.
	if thumbTime != 1500 || thumbKey == oldThumb || storage.ClipKeyNamespace(thumbKey) != storage.NamespaceThumbnails {
		t.Fatalf("thumb %s at %d", thumbKey, thumbTime)
	}
	if ok, _ := f.storage.Thumbnails.Exists(thumbKey); !ok {
		t.Fatal("poster not stored")
	}
	for _, width := range media.ThumbnailWidths {
		if ok, _ := f.storage.Thumbnails.Exists(media.ThumbnailVariantKey(thumbKey, width)); !ok {
			t.Fatalf("variant %d missing", width)
		}
	}
	f.waitDeletions()
	if ok, _ := f.storage.Thumbnails.Exists(oldThumb); ok {
		t.Fatal("previous poster survives")
	}
	if ok, _ := f.storage.Thumbnails.Exists(thumbKey); !ok {
		t.Fatal("new poster deleted")
	}

	// Admins may pick too.
	check(poster(admin, id, map[string]any{"timeMs": 600}), http.StatusOK, "")

	image := f.readyClip(alice.ID, "image", "img", "image/png", nil)
	check(poster(c, image, map[string]any{"timeMs": 0}), http.StatusBadRequest, "bad_request")
	noDuration := f.readyClip(alice.ID, "video", key, "video/mp4", nil)
	check(poster(c, noDuration, map[string]any{"timeMs": 0}), http.StatusBadRequest, "bad_request")
	f.Exec(`update clip set status = 'processing' where id = $1`, noDuration)
	check(poster(c, noDuration, map[string]any{"timeMs": 0}), http.StatusConflict, "clip_state_conflict")
}

func TestSetClipPosterRateLimit(t *testing.T) {
	t.Parallel()
	f := setup(t)
	_, c := f.NewUser(testutil.UserOptions{})
	missing := "00000000-0000-4000-8000-000000000000"
	for range 20 {
		c.Do("POST", "/api/v1/clips/"+missing+"/poster", map[string]any{"timeMs": 0}).Expect(t, http.StatusNotFound)
	}
	res := c.Do("POST", "/api/v1/clips/"+missing+"/poster", map[string]any{"timeMs": 0})
	spectest.Check(t, res.Expect(t, http.StatusTooManyRequests), "setClipPoster")
}

type endOfBody func()

func (end endOfBody) Read([]byte) (int, error) {
	end()
	return 0, io.EOF
}

func TestReplaceClipImage(t *testing.T) {
	t.Parallel()
	testutil.FFmpegTools(t)
	f := setup(t)
	ctx := context.Background()
	alice, c := f.NewUser(testutil.UserOptions{})
	_, bob := f.NewUser(testutil.UserOptions{})
	_, admin := f.NewUser(testutil.UserOptions{Role: "admin"})

	id := f.readyClip(alice.ID, "image", "placeholder", "image/png", nil)
	oldSource := f.storeSource(id, "source-old", bytes.NewReader(mediatest.PNG(t, 8, 8)))
	oldThumb := storage.ClipAssetDir(id) + "/thumb-old.jpg"
	if _, err := f.storage.Thumbnails.Put(oldThumb, strings.NewReader("old")); err != nil {
		t.Fatal(err)
	}
	f.Exec(`update clip set source_key = $2, thumb_key = $3 where id = $1`, id, oldSource, oldThumb)
	version := clips.AssetVersion(oldSource)
	edited := mediatest.PNG(t, 64, 48)

	replace := func(client *testutil.Client, clipID, v string, body any, contentType string) *testutil.Response {
		path := "/api/v1/clips/" + clipID + "/image"
		if v != "" {
			path += "?sourceVersion=" + v
		}
		return client.Do("PUT", path, body, "Content-Type", contentType)
	}
	check := checkOperation(t, "replaceClipImage")

	check(replace(f.Client, id, version, edited, "image/png"), http.StatusUnauthorized, "")
	check(replace(bob, id, version, edited, "image/png"), http.StatusForbidden, "forbidden")
	check(replace(admin, id, version, edited, "image/png"), http.StatusForbidden, "forbidden")
	check(replace(c, "00000000-0000-4000-8000-000000000000", version, edited, "image/png"), http.StatusNotFound, "")
	check(replace(c, id, "", edited, "image/png"), http.StatusBadRequest, "validation_failed")
	check(replace(c, id, "stale", edited, "image/png"), http.StatusConflict, "clip_source_changed")
	check(replace(c, id, version, edited, "image/jpeg"), http.StatusUnsupportedMediaType, "unsupported_media_type")
	check(replace(c, id, version, []byte{}, "image/png"), http.StatusBadRequest, "bad_request")
	check(replace(c, id, version, []byte("not a png at all"), "image/png"), http.StatusBadRequest, "bad_request")

	// Commit another edit while the first is still reading the PNG. The
	// stale edit must clean up its own files and leave the winner intact.
	var res *testutil.Response
	body := io.MultiReader(bytes.NewReader(edited), endOfBody(func() {
		res = check(replace(c, id, version, chunked(edited), "image/png"), http.StatusOK, "")
	}))
	_, err := f.uploads.ReplaceImage(ctx, id, &alice, uploads.ImageEdit{
		SourceVersion: version, ContentType: "image/png", ContentLength: -1, Body: body,
	})
	if apiErr, ok := httpx.AsError(err); !ok || apiErr.Code != "clip_source_changed" {
		t.Fatalf("superseded edit: %v", err)
	}
	clip := testutil.ReadJSON[clipJSON](t, res)
	if clip.Width == nil || *clip.Width != 64 || *clip.Height != 48 || clip.SourceType == nil || *clip.SourceType != "image/png" ||
		clip.SourceVersion == nil || *clip.SourceVersion == version {
		t.Fatalf("clip = %s", res.Body)
	}
	var sourceKey, thumbKey string
	testutil.NoError(t, f.Pool.QueryRow(ctx, `select source_key, thumb_key from clip where id = $1`, id).Scan(&sourceKey, &thumbKey))
	path, _ := f.storage.Clips.Path(sourceKey)
	if data, err := os.ReadFile(path); err != nil || len(data) == 0 {
		t.Fatalf("new source: %v", err)
	}
	f.waitDeletions()
	dir := storage.ClipAssetDir(id)
	if got := testutil.FilesUnder(t, f.storage.Clips.Root(), dir); len(got) != 1 || got[0] != path {
		t.Fatalf("remaining sources = %v, want only %s", got, path)
	}
	if got := testutil.FilesUnder(t, f.storage.Thumbnails.Root(), dir); len(got) != 1+len(media.ThumbnailWidths) {
		t.Fatalf("unexpected thumbnails after edit: %v", got)
	}
	for _, gone := range []struct {
		store *storage.Store
		key   string
	}{{f.storage.Clips, oldSource}, {f.storage.Thumbnails, oldThumb}} {
		if ok, _ := gone.store.Exists(gone.key); ok {
			t.Fatalf("%s survives", gone.key)
		}
	}
	// The old version is stale now.
	check(replace(c, id, version, edited, "image/png"), http.StatusConflict, "clip_source_changed")

	// Over the admin's screenshot limit.
	if _, err := f.cfg.ReplaceUploadLimits(ctx, config.UploadLimitsRequest{
		ScreenshotMaxBytes: httpx.Optional[int64]{Set: true, Value: 1024},
	}); err != nil {
		t.Fatal(err)
	}
	big := bytes.Repeat([]byte{1}, 2048)
	newVersion := *clip.SourceVersion
	check(replace(c, id, newVersion, big, "image/png"), http.StatusRequestEntityTooLarge, "payload_too_large")
	check(replace(c, id, newVersion, chunked(big), "image/png"), http.StatusRequestEntityTooLarge, "payload_too_large")

	video := f.readyClip(alice.ID, "video", "v", "video/mp4", new(int32(1000)))
	check(replace(c, video, clips.AssetVersion("v"), edited, "image/png"), http.StatusBadRequest, "bad_request")
	f.Exec(`update clip set status = 'processing' where id = $1`, video)
	check(replace(c, video, clips.AssetVersion("v"), edited, "image/png"), http.StatusConflict, "clip_state_conflict")
}

// TestMultipartUploadEndToEnd sends a real MP4 larger than one part through
// create, parts (out of order), complete and finalize.
func TestMultipartUploadEndToEnd(t *testing.T) {
	t.Parallel()
	f := setup(t)
	alice, c := f.NewUser(testutil.UserOptions{})
	dir := t.TempDir()
	mp4 := makeMP4(t, dir, 1)
	partSize := storage.UploadPartSize
	padMP4(t, mp4, partSize+partSize/4)
	info, err := os.Stat(mp4)
	testutil.NoError(t, err)
	size := info.Size()
	f.setQuota(alice.ID, size)

	id := createOK(t, c, createBody{"contentType": "video/mp4", "sizeBytes": size, "title": "big one"})
	parts := int((size + partSize - 1) / partSize)
	if parts != 2 {
		t.Fatalf("parts = %d", parts)
	}
	send := func(n int) {
		file, err := os.Open(mp4)
		testutil.NoError(t, err)
		defer file.Close()
		offset := int64(n-1) * partSize
		length := min(partSize, size-offset)
		body := io.NewSectionReader(file, offset, length)
		spectest.Check(t, putPart(c, id, n, body).Expect(t, http.StatusNoContent), "uploadClipPart")
	}
	send(2)
	send(1)
	send(2) // a repeat replaces the part
	spectest.Check(t, c.Do("POST", "/api/v1/clips/"+id+"/upload/complete", nil).Expect(t, http.StatusNoContent), "completeClipUpload")
	spectest.Check(t, c.Do("POST", "/api/v1/clips/"+id+"/upload/complete", nil).Expect(t, http.StatusNoContent), "completeClipUpload")

	staged, err := f.storage.Clips.Path(f.ticket(id).StorageKey)
	testutil.NoError(t, err)
	if hashFile(t, staged) != hashFile(t, mp4) {
		t.Fatal("joined upload differs from the source")
	}
	probe, err := f.tools.ProbeMedia(context.Background(), staged)
	if err != nil || probe.VideoCodec == "" {
		t.Fatalf("probe joined upload: %+v %v", probe, err)
	}
	if _, err := os.Stat(staged + ".parts"); !os.IsNotExist(err) {
		t.Fatalf("parts folder survives: %v", err)
	}

	res := spectest.Check(t, finalize(c, id).Expect(t, http.StatusOK), "finalizeClip")
	clip := testutil.ReadJSON[clipJSON](t, res)
	if clip.Status != "processing" || *clip.SourceSizeBytes != size {
		t.Fatalf("clip = %s", res.Body)
	}
}

func hashFile(t *testing.T, path string) [32]byte {
	t.Helper()
	file, err := os.Open(path)
	testutil.NoError(t, err)
	defer file.Close()
	h := sha256.New()
	if _, err := io.Copy(h, file); err != nil {
		t.Fatal(err)
	}
	var out [32]byte
	copy(out[:], h.Sum(nil))
	return out
}
