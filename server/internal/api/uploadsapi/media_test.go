package uploadsapi

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"image/jpeg"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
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

	// The last frame of the kept range, which ends before 1500 ms.
	res := check(poster(c, id, map[string]any{"timeMs": 99999}), http.StatusOK, "")
	clip := testutil.ReadJSON[clipJSON](t, res)
	if clip.ThumbVersion == nil || clip.ThumbBlurHash == nil {
		t.Fatalf("clip = %s", res.Body)
	}
	var thumbKey string
	var thumbTime int
	testutil.NoError(t, f.Pool.QueryRow(ctx, `select thumb_key, thumb_time_ms from clip where id = $1`, id).Scan(&thumbKey, &thumbTime))
	if thumbTime != 1480 || thumbKey == oldThumb || storage.ClipKeyNamespace(thumbKey) != storage.NamespaceThumbnails {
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

	// Admins may pick too. Once the cut is committed, its own file supplies
	// the frame; this one is two seconds of black, unlike the source.
	cutKey := f.storeSource(id, "cut-abc.mp4", bytes.NewReader(blackMP4(t)))
	f.Exec(`update clip set cut_key = $2 where id = $1`, id, cutKey)
	res = check(poster(admin, id, map[string]any{"timeMs": 612}), http.StatusOK, "")
	testutil.NoError(t, f.Pool.QueryRow(ctx, `select thumb_key, thumb_time_ms from clip where id = $1`, id).Scan(&thumbKey, &thumbTime))
	path, err := f.storage.Thumbnails.LocalPath(thumbKey)
	testutil.NoError(t, err)
	if r, g, b := centerColor(t, path); r > 8 || g > 8 || b > 8 || thumbTime != 600 {
		t.Fatalf("poster of the cut shows #%02x%02x%02x at %d ms", r, g, b, thumbTime)
	}

	// A cut missing from the storage is the server's fault.
	f.Exec(`update clip set cut_key = $2 where id = $1`, id, storage.ClipAssetDir(id)+"/cut-missing.mp4")
	if res := poster(c, id, map[string]any{"timeMs": 612}); res.StatusCode != http.StatusInternalServerError {
		t.Fatalf("poster of a missing cut: %d %s", res.StatusCode, res.Body)
	}

	image := f.readyClip(alice.ID, "image", "img", "image/png", nil)
	check(poster(c, image, map[string]any{"timeMs": 0}), http.StatusBadRequest, "bad_request")
	noDuration := f.readyClip(alice.ID, "video", key, "video/mp4", nil)
	check(poster(c, noDuration, map[string]any{"timeMs": 0}), http.StatusBadRequest, "bad_request")
	f.Exec(`update clip set status = 'processing' where id = $1`, noDuration)
	check(poster(c, noDuration, map[string]any{"timeMs": 0}), http.StatusConflict, "clip_state_conflict")
}

// blackMP4 is two seconds of black.
func blackMP4(t *testing.T) []byte {
	t.Helper()
	out := filepath.Join(t.TempDir(), "black.mp4")
	cmd := exec.Command("ffmpeg", "-loglevel", "error", "-f", "lavfi", "-i", "color=black:size=320x240:rate=25:duration=2",
		"-c:v", "libx264", "-pix_fmt", "yuv420p", out)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("ffmpeg: %v\n%s", err, output)
	}
	data, err := os.ReadFile(out)
	testutil.NoError(t, err)
	return data
}

func centerColor(t *testing.T, path string) (r, g, b uint32) {
	t.Helper()
	file, err := os.Open(path)
	testutil.NoError(t, err)
	defer file.Close()
	img, err := jpeg.Decode(file)
	testutil.NoError(t, err)
	r, g, b, _ = img.At(img.Bounds().Dx()/2, img.Bounds().Dy()/2).RGBA()
	return r >> 8, g >> 8, b >> 8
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

func TestReplaceClipImageQuota(t *testing.T) {
	t.Parallel()
	testutil.FFmpegTools(t)
	f := setup(t)
	alice, c := f.NewUser(testutil.UserOptions{})
	check := checkOperation(t, "replaceClipImage")
	replace := func(id string, png []byte) *testutil.Response {
		version := clips.AssetVersion(testutil.Value[string](t, f.Pool, `select source_key from clip where id = $1`, id))
		return c.Do("PUT", "/api/v1/clips/"+id+"/image?sourceVersion="+version, png, "Content-Type", "image/png")
	}
	size := func(id string) int64 {
		return testutil.Value[int64](t, f.Pool, `select source_size_bytes from clip where id = $1`, id)
	}
	newShot := func() string {
		id := f.readyClip(alice.ID, "image", "placeholder", "image/png", nil)
		f.Exec(`update clip set source_key = $2 where id = $1`, id, f.storeSource(id, "source-old", strings.NewReader("old")))
		return id
	}
	small, large := mediatest.PNG(t, 16, 16), mediatest.PNG(t, 640, 480)

	id, other := newShot(), newShot()
	check(replace(id, large), http.StatusOK, "")
	largeSize := size(id)
	check(replace(id, small), http.StatusOK, "")
	smallSize := size(id)
	if smallSize >= largeSize {
		t.Fatalf("sizes %d and %d", smallSize, largeSize)
	}

	// One byte short of the larger image, next to the other clip's 100.
	f.setQuota(alice.ID, 100+largeSize-1)
	before := testutil.Value[string](t, f.Pool, `select source_key || thumb_key from clip where id = $1`, id)
	res := check(replace(id, large), http.StatusRequestEntityTooLarge, "storage_quota_exceeded")
	var body struct {
		Error struct {
			Details struct{ UsedBytes, QuotaBytes int64 } `json:"details"`
		} `json:"error"`
	}
	testutil.NoError(t, json.Unmarshal(res.Body, &body))
	if d := body.Error.Details; d.UsedBytes != 100+smallSize || d.QuotaBytes != 100+largeSize-1 {
		t.Fatalf("details = %+v", d)
	}
	if after := testutil.Value[string](t, f.Pool, `select source_key || thumb_key from clip where id = $1`, id); after != before || size(id) != smallSize {
		t.Fatal("refused edit changed the clip")
	}
	f.waitDeletions()
	if files := testutil.FilesUnder(t, f.storage.Clips.Root(), storage.ClipAssetDir(id)); len(files) != 1 {
		t.Fatalf("files after a refused edit: %v", files)
	}
	f.setQuota(alice.ID, 100+largeSize)
	check(replace(id, large), http.StatusOK, "")

	// Over the quota, an edit that takes no more space still works.
	f.setQuota(alice.ID, 1)
	check(replace(id, large), http.StatusOK, "")
	check(replace(id, small), http.StatusOK, "")
	check(replace(id, large), http.StatusRequestEntityTooLarge, "storage_quota_exceeded")

	// Two edits that fit alone but not together: only one may win.
	f.setQuota(alice.ID, smallSize+largeSize)
	check(replace(other, small), http.StatusOK, "")
	statuses := make(chan int, 2)
	for _, id := range []string{id, other} {
		go func() { statuses <- replace(id, large).StatusCode }()
	}
	if a, b := <-statuses, <-statuses; min(a, b) != http.StatusOK || max(a, b) != http.StatusRequestEntityTooLarge {
		t.Fatalf("concurrent edits answered %d and %d", a, b)
	}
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
