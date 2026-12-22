package mediaapi

import (
	"bytes"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/elster-works/funkbild/server/internal/clips"
	"github.com/elster-works/funkbild/server/internal/spectest"
	"github.com/elster-works/funkbild/server/internal/testutil"
)

func expect(t *testing.T, res *testutil.Response, status int, operationID string) *testutil.Response {
	t.Helper()
	return spectest.Check(t, res.Expect(t, status), operationID)
}

func expectNotFound(t *testing.T, res *testutil.Response, operationID, message string) {
	t.Helper()
	expect(t, res, 404, operationID)
	if !bytes.Contains(res.Body, []byte(`"message":"`+message+`"`)) {
		t.Errorf("404 body = %s, want message %q", res.Body, message)
	}
}

func header(t *testing.T, res *testutil.Response, name, want string) {
	t.Helper()
	if got := res.Header.Get(name); got != want {
		t.Errorf("%s %s: %s = %q, want %q", res.Request.Method, res.Request.URL, name, got, want)
	}
}

func noHeader(t *testing.T, res *testutil.Response, name string) {
	t.Helper()
	if got, ok := res.Header[http.CanonicalHeaderKey(name)]; ok {
		t.Errorf("%s: unexpected %s %q", res.Request.URL, name, got)
	}
}

// Range, conditional and HEAD handling is shared by every ranged route;
// it is exercised in full on getClipSource.
func TestClipSourceRanges(t *testing.T) {
	f := newFixture(t, true)
	c := f.clip(clipRow{})
	body := pattern(1000)
	f.put(f.storage.Clips, c.SourceKey, body)
	path := "/api/v1/clips/" + c.ID + "/media/source?v=x"
	etag := `"src-` + clips.AssetVersion(c.SourceKey) + `"`

	// Anonymous playback works even while browsing requires sign-in.
	full := expect(t, f.Client.Get(path), 200, "getClipSource")
	if !bytes.Equal(full.Body, body) {
		t.Fatalf("full body differs (%d bytes)", len(full.Body))
	}
	header(t, full, "Content-Type", "video/mp4")
	header(t, full, "Content-Length", "1000")
	header(t, full, "Accept-Ranges", "bytes")
	header(t, full, "Cache-Control", "public, no-cache, must-revalidate")
	header(t, full, "ETag", etag)
	lastModified := full.Header.Get("Last-Modified")
	if lastModified == "" || !strings.HasSuffix(lastModified, " GMT") {
		t.Errorf("Last-Modified = %q", lastModified)
	}

	head := expect(t, f.Client.Do("HEAD", path, nil), 200, "getClipSource")
	header(t, head, "Content-Length", "1000")
	header(t, head, "ETag", etag)

	partial := []struct {
		rangeHeader string
		start, end  int
	}{
		{"bytes=0-0", 0, 0},
		{"bytes=0-9", 0, 9},
		{"bytes=999-", 999, 999},
		{" bytes=10-19 ", 10, 19},
		{"Bytes=1-2", 1, 2},
		{"BYTES=-5", 995, 999},
		{"bytes=990-", 990, 999},
		{"bytes=500-5000", 500, 999},
		{"bytes=-5", 995, 999},
		{"bytes=-1000", 0, 999},
		{"bytes=-5000", 0, 999},
		{"bytes=-99999999999999999999", 0, 999},
		{"bytes=0-99999999999999999999999", 0, 999},
	}
	for _, tc := range partial {
		res := expect(t, f.Client.Get(path, "Range", tc.rangeHeader), 206, "getClipSource")
		if !bytes.Equal(res.Body, body[tc.start:tc.end+1]) {
			t.Errorf("%q: body is %d bytes, want %d-%d", tc.rangeHeader, len(res.Body), tc.start, tc.end)
		}
		header(t, res, "Content-Range", "bytes "+strconv.Itoa(tc.start)+"-"+strconv.Itoa(tc.end)+"/1000")
		header(t, res, "Content-Length", strconv.Itoa(tc.end-tc.start+1))
		header(t, res, "Content-Type", "video/mp4")
		header(t, res, "ETag", etag)
		header(t, res, "Accept-Ranges", "bytes")
	}
	// Range has no meaning for HEAD, not even one GET would answer with 416.
	for _, value := range []string{"bytes=0-9", "bytes=1000-"} {
		head := expect(t, f.Client.Do("HEAD", path, nil, "Range", value), 200, "getClipSource")
		header(t, head, "Content-Length", "1000")
		header(t, head, "Content-Range", "")
		header(t, head, "Accept-Ranges", "bytes")
	}

	for _, unsatisfiable := range []string{"bytes=1000-", "bytes=5000-6000", "bytes=20-10", "bytes=-0", "bytes=99999999999999999999-"} {
		res := expect(t, f.Client.Get(path, "Range", unsatisfiable), 416, "getClipSource")
		if res.ErrorCode() != "range_not_satisfiable" {
			t.Errorf("%q: code %q", unsatisfiable, res.ErrorCode())
		}
		header(t, res, "Content-Range", "bytes */1000")
		header(t, res, "ETag", etag)
		header(t, res, "Cache-Control", "public, no-cache, must-revalidate")
		header(t, res, "Accept-Ranges", "bytes")
		header(t, res, "Last-Modified", lastModified)
	}

	// Forms outside the one understood range are ignored.
	for _, ignored := range []string{"bytes=0-1,5-6", "items=0-1", "bytes=-", "bytes=a-b", "bytes 0-1", "bytes =1-2", "bytes=1--2", "bytes=+1-2"} {
		res := expect(t, f.Client.Get(path, "Range", ignored), 200, "getClipSource")
		if len(res.Body) != 1000 {
			t.Errorf("%q: %d bytes", ignored, len(res.Body))
		}
	}

	// If-Range: exact ETag or Last-Modified keeps the range, anything else
	// gets the full body.
	for ifRange, want := range map[string]int{
		etag: 206, " " + etag + " ": 206, lastModified: 206,
		`"src-stale"`: 200, "W/" + etag: 200, "Mon, 01 Jan 2001 00:00:00 GMT": 200,
	} {
		expect(t, f.Client.Get(path, "Range", "bytes=0-9", "If-Range", ifRange), want, "getClipSource")
	}

	// If-None-Match comes first, and wins over Range.
	for _, inm := range []string{etag, "W/" + etag, "*", `"other", ` + etag, ` W/"x" ,` + etag + ` `} {
		res := expect(t, f.Client.Get(path, "If-None-Match", inm, "Range", "bytes=0-9"), 304, "getClipSource")
		header(t, res, "ETag", etag)
		header(t, res, "Last-Modified", lastModified)
		header(t, res, "Accept-Ranges", "bytes")
		header(t, res, "Cache-Control", "public, no-cache, must-revalidate")
		noHeader(t, res, "Content-Type")
	}
	expect(t, f.Client.Do("HEAD", path, nil, "If-None-Match", etag), 304, "getClipSource")
	expect(t, f.Client.Get(path, "If-None-Match", `"src-other"`), 200, "getClipSource")
	expect(t, f.Client.Get(path, "If-None-Match", ""), 200, "getClipSource")

	// The uppercase id is the same clip; a malformed id is a 400.
	expect(t, f.Client.Get("/api/v1/clips/"+strings.ToUpper(c.ID)+"/media/source"), 200, "getClipSource")
	res := expect(t, f.Client.Get("/api/v1/clips/not-a-uuid/media/source"), 400, "getClipSource")
	if res.ErrorCode() != "validation_failed" {
		t.Errorf("bad id code %q", res.ErrorCode())
	}

	// An empty file: any range is unsatisfiable, the full body is empty.
	empty := f.clip(clipRow{Title: "empty"})
	f.put(f.storage.Clips, empty.SourceKey, nil)
	emptyPath := "/api/v1/clips/" + empty.ID + "/media/source"
	for _, r := range []string{"bytes=0-", "bytes=-1"} {
		res := expect(t, f.Client.Get(emptyPath, "Range", r), 416, "getClipSource")
		header(t, res, "Content-Range", "bytes */0")
	}
	header(t, f.Client.Get(emptyPath).Expect(t, 200), "Content-Length", "0")
}

func TestClipSourceAccess(t *testing.T) {
	f := newFixture(t, false)
	body := []byte("source bytes")
	cutBody := []byte("cut bytes")
	path := func(id string) string { return "/api/v1/clips/" + id + "/media/source" }

	// The cut shadows the stored source, under its own version.
	cut := f.clip(clipRow{Cut: true, SourceType: "video/quicktime"})
	f.put(f.storage.Clips, cut.SourceKey, body)
	f.put(f.storage.Clips, cut.CutKey, cutBody)
	res := expect(t, f.Client.Get(path(cut.ID)), 200, "getClipSource")
	if string(res.Body) != string(cutBody) {
		t.Errorf("cut clip served %q", res.Body)
	}
	header(t, res, "Content-Type", "video/mp4")
	header(t, res, "ETag", `"src-`+clips.AssetVersion(cut.CutKey)+`"`)

	// Screenshots serve the image with its stored type.
	shot := f.clip(clipRow{MediaKind: clips.MediaImage, SourceType: "image/png"})
	f.put(f.storage.Clips, shot.SourceKey, body)
	header(t, expect(t, f.Client.Get(path(shot.ID)), 200, "getClipSource"), "Content-Type", "image/png")

	private := f.clip(clipRow{Privacy: clips.PrivacyPrivate})
	f.put(f.storage.Clips, private.SourceKey, body)
	expectNotFound(t, f.Client.Get(path(private.ID)), "getClipSource", "Not found")
	expectNotFound(t, f.asOther.Get(path(private.ID)), "getClipSource", "Not found")
	header(t, expect(t, f.asAuthor.Get(path(private.ID)), 200, "getClipSource"),
		"Cache-Control", "private, no-cache, must-revalidate")
	expect(t, f.asAdmin.Get(path(private.ID)), 200, "getClipSource")

	unlisted := f.clip(clipRow{Privacy: clips.PrivacyUnlisted})
	f.put(f.storage.Clips, unlisted.SourceKey, body)
	header(t, expect(t, f.Client.Get(path(unlisted.ID)), 200, "getClipSource"),
		"Cache-Control", "private, no-cache, must-revalidate")

	// A disabled author's clips are hidden from everyone but admins, the
	// author included: a disabled account has no owner rights.
	hidden := f.clip(clipRow{Author: f.disabled.ID})
	f.put(f.storage.Clips, hidden.SourceKey, body)
	expectNotFound(t, f.Client.Get(path(hidden.ID)), "getClipSource", "Not found")
	expectNotFound(t, f.asDisabled.Get(path(hidden.ID)), "getClipSource", "Not found")
	expect(t, f.asAdmin.Get(path(hidden.ID)), 200, "getClipSource")

	// Playback needs status ready for everyone, the owner included.
	processing := f.clip(clipRow{Status: clips.StatusProcessing})
	f.put(f.storage.Clips, processing.SourceKey, body)
	expectNotFound(t, f.asAuthor.Get(path(processing.ID)), "getClipSource", "Clip not ready")
	expectNotFound(t, f.asAdmin.Get(path(processing.ID)), "getClipSource", "Clip not ready")

	nothing := f.clip(clipRow{NoSource: true})
	expectNotFound(t, f.Client.Get(path(nothing.ID)), "getClipSource", "Source unavailable")
	gone := f.clip(clipRow{})
	expectNotFound(t, f.Client.Get(path(gone.ID)), "getClipSource", "Source unavailable")
	if !strings.Contains(f.logs.String(), "bytes missing under "+gone.SourceKey) {
		t.Error("missing bytes were not logged")
	}
	expectNotFound(t, f.Client.Get(path("8d3c9a4e-0000-4000-8000-000000000000")), "getClipSource", "Not found")
	// A conditional request for missing bytes is still a 404.
	expectNotFound(t, f.Client.Get(path(gone.ID), "If-None-Match", "*"), "getClipSource", "Source unavailable")
}

func TestClipOriginalAndWaveform(t *testing.T) {
	for _, gated := range []bool{false, true} {
		f := newFixture(t, gated)
		c := f.clip(clipRow{Cut: true, Waveform: true})
		f.put(f.storage.Clips, c.SourceKey, []byte("the uncut source"))
		f.put(f.storage.Clips, c.CutKey, []byte("cut"))
		f.put(f.storage.Clips, c.WaveformKey, []byte("aac audio"))
		original := "/api/v1/clips/" + c.ID + "/media/original"
		waveform := "/api/v1/clips/" + c.ID + "/media/waveform?v=1"

		res := expect(t, f.asAuthor.Get(original), 200, "getClipOriginal")
		if string(res.Body) != "the uncut source" {
			t.Errorf("original served %q", res.Body)
		}
		header(t, res, "ETag", `"orig-`+clips.AssetVersion(c.SourceKey)+`"`)
		header(t, res, "Cache-Control", "private, no-cache, must-revalidate")
		header(t, res, "Content-Type", "video/mp4")
		expect(t, f.asAdmin.Get(original), 200, "getClipOriginal")
		res = expect(t, f.asAuthor.Get(original, "Range", "bytes=4-8"), 206, "getClipOriginal")
		if string(res.Body) != "uncut" {
			t.Errorf("original range %q", res.Body)
		}
		expect(t, f.asAuthor.Get(original, "If-None-Match", res.Header.Get("ETag")), 304, "getClipOriginal")
		expect(t, f.asAuthor.Get(original, "Range", "bytes=100-"), 416, "getClipOriginal")
		expect(t, f.asAuthor.Do("HEAD", original, nil), 200, "getClipOriginal")

		res = expect(t, f.asAuthor.Get(waveform), 200, "getClipWaveform")
		header(t, res, "Content-Type", "audio/mp4")
		header(t, res, "ETag", `"wfm-`+clips.AssetVersion(c.WaveformKey)+`"`)
		header(t, res, "Cache-Control", "private, no-cache, must-revalidate")
		expect(t, f.asAdmin.Get(waveform), 200, "getClipWaveform")
		expect(t, f.asAuthor.Get(waveform, "Range", "bytes=-3"), 206, "getClipWaveform")
		expect(t, f.asAuthor.Get(waveform, "If-None-Match", res.Header.Get("ETag")), 304, "getClipWaveform")
		expect(t, f.asAuthor.Get(waveform, "Range", "bytes=50-"), 416, "getClipWaveform")

		// A public clip's original is still the owner's alone.
		expectNotFound(t, f.asOther.Get(original), "getClipOriginal", "Not found")
		expectNotFound(t, f.asOther.Get(waveform), "getClipWaveform", "Not found")
		if gated {
			expect(t, f.Client.Get(original), 401, "getClipOriginal")
			expect(t, f.Client.Get(waveform), 401, "getClipWaveform")
			expect(t, f.asDisabled.Get(original), 401, "getClipOriginal")
		} else {
			expectNotFound(t, f.Client.Get(original), "getClipOriginal", "Not found")
			expectNotFound(t, f.Client.Get(waveform), "getClipWaveform", "Not found")
			expect(t, f.Client.Get("/api/v1/clips/nope/media/original"), 400, "getClipOriginal")
		}

		// Any status is fine for the owner.
		failed := f.clip(clipRow{Status: clips.StatusFailed})
		f.put(f.storage.Clips, failed.SourceKey, []byte("x"))
		expect(t, f.asAuthor.Get("/api/v1/clips/"+failed.ID+"/media/original"), 200, "getClipOriginal")
		expectNotFound(t, f.asAuthor.Get("/api/v1/clips/"+failed.ID+"/media/waveform"), "getClipWaveform", "Waveform unavailable")
		noSource := f.clip(clipRow{NoSource: true})
		expectNotFound(t, f.asAuthor.Get("/api/v1/clips/"+noSource.ID+"/media/original"), "getClipOriginal", "Source unavailable")
	}
}

func TestClipRendition(t *testing.T) {
	f := newFixture(t, true)
	c := f.clip(clipRow{})
	key := f.rendition(c.ID, "720p", true)
	f.rendition(c.ID, "1080p", false) // no file behind it
	body := pattern(4096)
	f.put(f.storage.Clips, key, body)
	path := "/api/v1/clips/" + c.ID + "/media/renditions/720p?v=abc"
	etag := `"rnd-` + clips.AssetVersion(key) + `"`

	res := expect(t, f.Client.Get(path), 200, "getClipRendition")
	if !bytes.Equal(res.Body, body) {
		t.Error("rendition body differs")
	}
	header(t, res, "Content-Type", "video/mp4")
	header(t, res, "ETag", etag)
	header(t, res, "Cache-Control", "public, no-cache, must-revalidate")
	res = expect(t, f.Client.Get(path, "Range", "bytes=1024-2047"), 206, "getClipRendition")
	if !bytes.Equal(res.Body, body[1024:2048]) {
		t.Error("rendition range differs")
	}
	expect(t, f.Client.Get(path, "If-None-Match", etag), 304, "getClipRendition")
	expect(t, f.Client.Get(path, "Range", "bytes=4096-"), 416, "getClipRendition")
	expect(t, f.Client.Do("HEAD", path, nil), 200, "getClipRendition")

	expectNotFound(t, f.Client.Get("/api/v1/clips/"+c.ID+"/media/renditions/480p"), "getClipRendition", "Rendition unavailable")
	expectNotFound(t, f.Client.Get("/api/v1/clips/"+c.ID+"/media/renditions/1080p"), "getClipRendition", "Rendition unavailable")
	res = expect(t, f.Client.Get("/api/v1/clips/"+c.ID+"/media/renditions/"+strings.Repeat("a", 65)), 400, "getClipRendition")
	if res.ErrorCode() != "validation_failed" {
		t.Errorf("long name code %q", res.ErrorCode())
	}
	expect(t, f.Client.Get("/api/v1/clips/bad/media/renditions/720p"), 400, "getClipRendition")

	private := f.clip(clipRow{Privacy: clips.PrivacyPrivate})
	f.put(f.storage.Clips, f.rendition(private.ID, "720p", false), body)
	expectNotFound(t, f.Client.Get("/api/v1/clips/"+private.ID+"/media/renditions/720p"), "getClipRendition", "Not found")
	header(t, expect(t, f.asAuthor.Get("/api/v1/clips/"+private.ID+"/media/renditions/720p"), 200, "getClipRendition"),
		"Cache-Control", "private, no-cache, must-revalidate")
	// The hidden clip's rendition name is not probed: a missing name on a
	// private clip is the same plain 404 as the clip itself.
	expectNotFound(t, f.Client.Get("/api/v1/clips/"+private.ID+"/media/renditions/nope"), "getClipRendition", "Not found")
}

func TestClipThumbnail(t *testing.T) {
	f := newFixture(t, true)
	c := f.clip(clipRow{Thumb: true})
	jpeg := []byte("jpeg bytes")
	webp := []byte("webp 320")
	f.put(f.storage.Thumbnails, c.ThumbKey, jpeg)
	f.put(f.storage.Thumbnails, c.ThumbKey+".w320.webp", webp)
	path := "/api/v1/clips/" + c.ID + "/media/thumbnail"
	jpegETag := clips.ThumbnailETag(c.ThumbKey)
	webpETag := clips.ThumbnailETag(c.ThumbKey + ".w320.webp")

	res := expect(t, f.Client.Get(path+"?v=1"), 200, "getClipThumbnail")
	if string(res.Body) != string(jpeg) {
		t.Errorf("thumbnail %q", res.Body)
	}
	header(t, res, "Content-Type", "image/jpeg")
	header(t, res, "Content-Length", strconv.Itoa(len(jpeg)))
	header(t, res, "ETag", jpegETag)
	header(t, res, "Cache-Control", "public, no-cache, must-revalidate")
	noHeader(t, res, "Accept-Ranges")
	noHeader(t, res, "Last-Modified")
	if want := `"thumb1-` + clips.AssetVersion(c.ThumbKey) + `"`; jpegETag != want {
		t.Errorf("thumbnail ETag %s, want %s", jpegETag, want)
	}
	header(t, expect(t, f.Client.Do("HEAD", path, nil), 200, "getClipThumbnail"), "Content-Length", strconv.Itoa(len(jpeg)))
	// No Range support: the header is ignored.
	if res := expect(t, f.Client.Get(path, "Range", "bytes=0-1"), 200, "getClipThumbnail"); len(res.Body) != len(jpeg) {
		t.Error("thumbnail honoured Range")
	}

	res = expect(t, f.Client.Get(path+"?w=320&v=1"), 200, "getClipThumbnail")
	if string(res.Body) != string(webp) {
		t.Errorf("variant %q", res.Body)
	}
	header(t, res, "Content-Type", "image/webp")
	header(t, res, "ETag", webpETag)

	// A variant that was never written falls back to the JPEG, under the
	// JPEG's validator.
	res = expect(t, f.Client.Get(path+"?w=640"), 200, "getClipThumbnail")
	header(t, res, "Content-Type", "image/jpeg")
	header(t, res, "ETag", jpegETag)

	res = expect(t, f.Client.Get(path, "If-None-Match", "W/"+jpegETag), 304, "getClipThumbnail")
	header(t, res, "ETag", jpegETag)
	header(t, res, "Cache-Control", "public, no-cache, must-revalidate")
	expect(t, f.Client.Get(path+"?w=640", "If-None-Match", jpegETag), 304, "getClipThumbnail")
	// A cached variant revalidates without touching storage, so it still
	// answers 304 after the file is gone.
	testutil.NoError(t, f.storage.Thumbnails.Delete(c.ThumbKey+".w320.webp"))
	expect(t, f.Client.Get(path+"?w=320", "If-None-Match", webpETag), 304, "getClipThumbnail")
	// A stale variant validator gets the JPEG once the variant is gone.
	header(t, expect(t, f.Client.Get(path+"?w=320", "If-None-Match", `"thumb1-old"`), 200, "getClipThumbnail"),
		"ETag", jpegETag)

	for _, bad := range []string{"?w=100", "?w=abc", "?w=320.0"} {
		res := expect(t, f.Client.Get(path+bad), 400, "getClipThumbnail")
		if res.ErrorCode() != "validation_failed" {
			t.Errorf("%s: %s", bad, res.ErrorCode())
		}
	}
	expect(t, f.Client.Get("/api/v1/clips/zzz/media/thumbnail"), 400, "getClipThumbnail")

	noThumb := f.clip(clipRow{})
	expectNotFound(t, f.Client.Get("/api/v1/clips/"+noThumb.ID+"/media/thumbnail"), "getClipThumbnail", "No thumbnail")
	lost := f.clip(clipRow{Thumb: true})
	expectNotFound(t, f.Client.Get("/api/v1/clips/"+lost.ID+"/media/thumbnail"), "getClipThumbnail", "No thumbnail")

	// Owners see thumbnails of in-flight uploads, privately cached; others
	// do not see them at all.
	pending := f.clip(clipRow{Thumb: true, Status: clips.StatusProcessing})
	f.put(f.storage.Thumbnails, pending.ThumbKey, jpeg)
	pendingPath := "/api/v1/clips/" + pending.ID + "/media/thumbnail"
	expectNotFound(t, f.Client.Get(pendingPath), "getClipThumbnail", "Not found")
	header(t, expect(t, f.asAuthor.Get(pendingPath), 200, "getClipThumbnail"),
		"Cache-Control", "private, no-cache, must-revalidate")

	private := f.clip(clipRow{Thumb: true, Privacy: clips.PrivacyPrivate})
	f.put(f.storage.Thumbnails, private.ThumbKey, jpeg)
	expectNotFound(t, f.Client.Get("/api/v1/clips/"+private.ID+"/media/thumbnail"), "getClipThumbnail", "Not found")
	expect(t, f.asAdmin.Get("/api/v1/clips/"+private.ID+"/media/thumbnail"), 200, "getClipThumbnail")
	hidden := f.clip(clipRow{Thumb: true, Author: f.disabled.ID})
	f.put(f.storage.Thumbnails, hidden.ThumbKey, jpeg)
	expectNotFound(t, f.Client.Get("/api/v1/clips/"+hidden.ID+"/media/thumbnail"), "getClipThumbnail", "Not found")

	unlisted := f.clip(clipRow{Thumb: true, Privacy: clips.PrivacyUnlisted})
	f.put(f.storage.Thumbnails, unlisted.ThumbKey, jpeg)
	header(t, expect(t, f.Client.Get("/api/v1/clips/"+unlisted.ID+"/media/thumbnail"), 200, "getClipThumbnail"),
		"Cache-Control", "private, no-cache, must-revalidate")
}

func TestDownloadClip(t *testing.T) {
	f := newFixture(t, false)
	c := f.clip(clipRow{Title: `My clip: ünïcode (1)`, Cut: true})
	f.put(f.storage.Clips, c.SourceKey, []byte("source"))
	f.put(f.storage.Clips, c.CutKey, []byte("the cut"))
	path := "/api/v1/clips/" + c.ID + "/media/download"
	etag := `"src-` + clips.AssetVersion(c.CutKey) + `"`

	res := expect(t, f.Client.Get(path), 200, "downloadClip")
	if string(res.Body) != "the cut" {
		t.Errorf("download %q", res.Body)
	}
	header(t, res, "Content-Type", "video/mp4")
	header(t, res, "Content-Length", "7")
	header(t, res, "Content-Disposition",
		`attachment; filename="My_clip-_n_code_1_.mp4"; filename*=UTF-8''My%20clip-%20%C3%BCn%C3%AFcode%20%281%29.mp4`)
	header(t, res, "Cache-Control", "public, no-cache, must-revalidate")
	header(t, res, "ETag", etag)
	header(t, res, "Accept-Ranges", "bytes")
	if res.Header.Get("Last-Modified") == "" {
		t.Error("download without Last-Modified")
	}

	// Both If-None-Match (304) and Range (206) apply to resumable downloads.
	expect(t, f.Client.Get(path, "If-None-Match", etag), 304, "downloadClip")
	if res := expect(t, f.Client.Get(path, "Range", "bytes=0-1"), 206, "downloadClip"); string(res.Body) != "th" {
		t.Errorf("download range body: %q", res.Body)
	}
	head := expect(t, f.Client.Do("HEAD", path, nil), 200, "downloadClip")
	header(t, head, "Content-Length", "7")

	// Owners download in any status; others only ready clips.
	pending := f.clip(clipRow{Status: clips.StatusPending, Title: " "})
	f.put(f.storage.Clips, pending.SourceKey, []byte("x"))
	pendingPath := "/api/v1/clips/" + pending.ID + "/media/download"
	expectNotFound(t, f.Client.Get(pendingPath), "downloadClip", "Not found")
	res = expect(t, f.asAuthor.Get(pendingPath), 200, "downloadClip")
	header(t, res, "Content-Disposition", `attachment; filename="`+pending.ID+`.mp4"; filename*=UTF-8''`+pending.ID+`.mp4`)

	private := f.clip(clipRow{Privacy: clips.PrivacyPrivate})
	f.put(f.storage.Clips, private.SourceKey, []byte("x"))
	expectNotFound(t, f.Client.Get("/api/v1/clips/"+private.ID+"/media/download"), "downloadClip", "Not found")
	header(t, expect(t, f.asAuthor.Get("/api/v1/clips/"+private.ID+"/media/download"), 200, "downloadClip"),
		"Cache-Control", "private, no-cache, must-revalidate")

	nothing := f.clip(clipRow{NoSource: true})
	expectNotFound(t, f.Client.Get("/api/v1/clips/"+nothing.ID+"/media/download"), "downloadClip", "Unknown download")
	gone := f.clip(clipRow{})
	expectNotFound(t, f.Client.Get("/api/v1/clips/"+gone.ID+"/media/download"), "downloadClip", "Download unavailable")
	expect(t, f.Client.Get("/api/v1/clips/x/media/download"), 400, "downloadClip")

	gated := newFixture(t, true)
	g := gated.clip(clipRow{})
	gated.put(gated.storage.Clips, g.SourceKey, []byte("x"))
	expect(t, gated.Client.Get("/api/v1/clips/"+g.ID+"/media/download"), 401, "downloadClip")
	expect(t, gated.asOther.Get("/api/v1/clips/"+g.ID+"/media/download"), 200, "downloadClip")
}

func TestPendingPreviewAccess(t *testing.T) {
	f := newFixture(t, false)
	c := f.clip(clipRow{Status: clips.StatusPending, Privacy: clips.PrivacyPrivate, NoSource: true})
	f.Exec(`insert into upload_ticket(owner_id,target_id,storage_key,content_type,expected_bytes,expires_at,preview_jpeg)
        values ($1,$2,'test-key','video/mp4',123,now()+interval '1 hour',$3)`, f.author.ID, c.ID, []byte("preview"))
	path := "/api/v1/clips/" + c.ID + "/media/thumbnail?w=320"
	expectNotFound(t, f.Client.Get(path), "getClipThumbnail", "Not found")
	expectNotFound(t, f.asOther.Get(path), "getClipThumbnail", "Not found")
	res := expect(t, f.asAuthor.Get(path), 200, "getClipThumbnail")
	if string(res.Body) != "preview" {
		t.Fatal("wrong preview")
	}
	header(t, res, "Cache-Control", "private, no-cache, must-revalidate")
	header(t, res, "Content-Type", "image/jpeg")
	expect(t, f.asAuthor.Get(path, "If-None-Match", res.Header.Get("ETag")), 304, "getClipThumbnail")
}

const (
	revalidatePublic  = "public, no-cache, must-revalidate"
	revalidatePrivate = "private, no-cache, must-revalidate"
)

// Fresh caching needs v to name the current bytes of a ready, non-private
// clip by an active author. Every other request revalidates, and the value is
// the same on 200, 206, 304, 416 and HEAD.
func TestClipMediaCacheMatrix(t *testing.T) {
	f := newFixture(t, false)
	body := pattern(64)

	type row struct {
		name    string
		clip    clipRow
		viewer  *testutil.Client
		version string // "match", "stale" or ""
		video   string
		thumb   string
	}
	rows := []row{
		{"public match", clipRow{}, f.Client, "match",
			"public, max-age=3600, s-maxage=0, immutable", "public, max-age=86400, s-maxage=0, immutable"},
		{"public stale", clipRow{}, f.Client, "stale", revalidatePublic, revalidatePublic},
		{"public missing", clipRow{}, f.Client, "", revalidatePublic, revalidatePublic},
		{"unlisted match", clipRow{Privacy: clips.PrivacyUnlisted}, f.Client, "match",
			"private, max-age=3600, immutable", "private, max-age=86400, immutable"},
		{"unlisted stale", clipRow{Privacy: clips.PrivacyUnlisted}, f.Client, "stale", revalidatePrivate, revalidatePrivate},
		{"unlisted missing", clipRow{Privacy: clips.PrivacyUnlisted}, f.Client, "", revalidatePrivate, revalidatePrivate},
		{"private match", clipRow{Privacy: clips.PrivacyPrivate}, f.asAuthor, "match", revalidatePrivate, revalidatePrivate},
		{"disabled author match", clipRow{Author: f.disabled.ID}, f.asAdmin, "match", revalidatePrivate, revalidatePrivate},
		// Playback needs ready, so only the thumbnail serves a processing clip.
		{"processing match", clipRow{Status: clips.StatusProcessing}, f.asAuthor, "match", "", revalidatePrivate},
	}
	for _, tc := range rows {
		t.Run(tc.name, func(t *testing.T) {
			tc.clip.Thumb = true
			c := f.clip(tc.clip)
			f.put(f.storage.Clips, c.SourceKey, body)
			rendition := f.rendition(c.ID, "720p", false)
			f.put(f.storage.Clips, rendition, body)
			f.put(f.storage.Thumbnails, c.ThumbKey, body)
			f.put(f.storage.Thumbnails, c.ThumbKey+".w640.webp", body)
			query := func(key string) string {
				switch tc.version {
				case "match":
					return "v=" + clips.AssetVersion(key)
				case "stale":
					return "v=" + clips.AssetVersion(key+"-old")
				}
				return ""
			}
			base := "/api/v1/clips/" + c.ID + "/media/"
			thumbs := []string{
				base + "thumbnail?" + query(c.ThumbKey),
				// Clients send the poster's version with every width.
				base + "thumbnail?w=640&" + query(c.ThumbKey),
			}
			for _, path := range thumbs {
				res := expect(t, tc.viewer.Get(path), 200, "getClipThumbnail")
				header(t, res, "Cache-Control", tc.thumb)
				header(t, expect(t, tc.viewer.Do("HEAD", path, nil), 200, "getClipThumbnail"), "Cache-Control", tc.thumb)
				header(t, expect(t, tc.viewer.Get(path, "If-None-Match", res.Header.Get("ETag")), 304, "getClipThumbnail"),
					"Cache-Control", tc.thumb)
			}
			if tc.video == "" {
				return
			}
			videos := []struct{ path, op string }{
				{base + "source?" + query(c.SourceKey), "getClipSource"},
				{base + "renditions/720p?" + query(rendition), "getClipRendition"},
			}
			for _, v := range videos {
				res := expect(t, tc.viewer.Get(v.path), 200, v.op)
				header(t, res, "Cache-Control", tc.video)
				header(t, expect(t, tc.viewer.Get(v.path, "Range", "bytes=0-9"), 206, v.op), "Cache-Control", tc.video)
				header(t, expect(t, tc.viewer.Get(v.path, "If-None-Match", res.Header.Get("ETag")), 304, v.op), "Cache-Control", tc.video)
				header(t, expect(t, tc.viewer.Get(v.path, "Range", "bytes=999-"), 416, v.op), "Cache-Control", tc.video)
				header(t, expect(t, tc.viewer.Do("HEAD", v.path, nil), 200, v.op), "Cache-Control", tc.video)
			}
		})
	}

	// The thumbnail version is the poster's, not the WebP variant's.
	c := f.clip(clipRow{Thumb: true})
	f.put(f.storage.Thumbnails, c.ThumbKey, body)
	f.put(f.storage.Thumbnails, c.ThumbKey+".w320.webp", body)
	path := "/api/v1/clips/" + c.ID + "/media/thumbnail?w=320&v=" + clips.AssetVersion(c.ThumbKey+".w320.webp")
	header(t, expect(t, f.Client.Get(path), 200, "getClipThumbnail"), "Cache-Control", revalidatePublic)

	// The JPEG sent in place of a missing WebP revalidates, so the WebP
	// replaces it once made, on 200 and 304 alike.
	fallback := "/api/v1/clips/" + c.ID + "/media/thumbnail?w=1280&v=" + clips.AssetVersion(c.ThumbKey)
	res := expect(t, f.Client.Get(fallback), 200, "getClipThumbnail")
	header(t, res, "Content-Type", "image/jpeg")
	header(t, res, "Cache-Control", revalidatePublic)
	header(t, expect(t, f.Client.Get(fallback, "If-None-Match", res.Header.Get("ETag")), 304, "getClipThumbnail"),
		"Cache-Control", revalidatePublic)
	// "*" does not say which file the client holds, so its 304 revalidates
	// too, for the variant as for the fallback.
	for _, width := range []string{"320", "1280"} {
		wildcard := "/api/v1/clips/" + c.ID + "/media/thumbnail?w=" + width + "&v=" + clips.AssetVersion(c.ThumbKey)
		header(t, expect(t, f.Client.Get(wildcard, "If-None-Match", "*"), 304, "getClipThumbnail"), "Cache-Control", revalidatePublic)
	}
	// A poster that storage lost is an error, and no error is kept as fresh.
	lost := f.clip(clipRow{Thumb: true})
	gone := expect(t, f.Client.Get("/api/v1/clips/"+lost.ID+"/media/thumbnail?v="+clips.AssetVersion(lost.ThumbKey)), 404, "getClipThumbnail")
	if cache := gone.Header.Get("Cache-Control"); strings.Contains(cache, "max-age") || strings.Contains(cache, "immutable") {
		t.Errorf("a missing thumbnail is cached: %q", cache)
	}

	// A pending upload preview always revalidates privately.
	pending := f.clip(clipRow{Status: clips.StatusPending, NoSource: true})
	f.Exec(`insert into upload_ticket(owner_id,target_id,storage_key,content_type,expected_bytes,expires_at,preview_jpeg)
		values ($1,$2,'test-key','video/mp4',123,now()+interval '1 hour',$3)`, f.author.ID, pending.ID, []byte("preview"))
	header(t, expect(t, f.asAuthor.Get("/api/v1/clips/"+pending.ID+"/media/thumbnail?v=x"), 200, "getClipThumbnail"),
		"Cache-Control", revalidatePrivate)

	// Original, waveform and download ignore v.
	owned := f.clip(clipRow{Waveform: true})
	f.put(f.storage.Clips, owned.SourceKey, body)
	f.put(f.storage.Clips, owned.WaveformKey, body)
	base := "/api/v1/clips/" + owned.ID + "/media/"
	for _, tc := range []struct{ path, op, want string }{
		{base + "original?v=" + clips.AssetVersion(owned.SourceKey), "getClipOriginal", revalidatePrivate},
		{base + "waveform?v=" + clips.AssetVersion(owned.WaveformKey), "getClipWaveform", revalidatePrivate},
		{base + "download?v=" + clips.AssetVersion(owned.SourceKey), "downloadClip", revalidatePublic},
	} {
		res := expect(t, f.asAuthor.Get(tc.path), 200, tc.op)
		header(t, res, "Cache-Control", tc.want)
		header(t, expect(t, f.asAuthor.Get(tc.path, "If-None-Match", res.Header.Get("ETag")), 304, tc.op), "Cache-Control", tc.want)
	}
	// A disabled author's download is private even to an admin.
	hidden := f.clip(clipRow{Author: f.disabled.ID})
	f.put(f.storage.Clips, hidden.SourceKey, body)
	header(t, expect(t, f.asAdmin.Get("/api/v1/clips/"+hidden.ID+"/media/download"), 200, "downloadClip"),
		"Cache-Control", revalidatePrivate)
}
