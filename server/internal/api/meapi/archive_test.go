package meapi_test

import (
	"archive/zip"
	"bytes"
	"io"
	"testing"
	"time"

	"github.com/elster-works/funkbild/server/internal/spectest"
	"github.com/elster-works/funkbild/server/internal/storage"
	"github.com/elster-works/funkbild/server/internal/testutil"
)

func TestDownloadMyClipsArchive(t *testing.T) {
	f := newFixture(t, nil)
	user, client := f.NewUser(testutil.UserOptions{})
	other, _ := f.NewUser(testutil.UserOptions{})
	base := time.Now().Add(-time.Hour)

	put := func(clipID, name string, data []byte) string {
		key := storage.ClipAssetDir(clipID) + "/" + name
		if _, err := f.storage.Clips.Put(key, bytes.NewReader(data)); err != nil {
			t.Fatal(err)
		}
		return key
	}
	type clipFile struct {
		title, contentType string
		data               []byte
		stored             bool // false: the row points at a missing object
		noSource           bool
	}
	big := bytes.Repeat([]byte("0123456789abcdef"), 20000) // several copy buffers
	files := []clipFile{
		{title: "  First clip ", contentType: "video/mp4", data: []byte("mp4 bytes"), stored: true},
		{title: "no source", noSource: true},
		{title: `a/b\c??d:e`, contentType: "image/png", data: big, stored: true},
		{title: "gone", contentType: "image/jpeg", stored: false},
		{title: "   ", contentType: "application/octet-stream", data: []byte("raw"), stored: true},
		{title: "shot", contentType: "image/webp", data: []byte{}, stored: true},
	}
	var ids []string
	for i, c := range files {
		id := f.insertClip(user.ID, c.title, "", "", 0, base.Add(time.Duration(i)*time.Second))
		ids = append(ids, id)
		switch {
		case c.noSource:
		case c.stored:
			key := put(id, "source.bin", c.data)
			f.Exec(`update clip set source_key = $2, source_content_type = $3 where id = $1`, id, key, c.contentType)
		default:
			f.Exec(`update clip set source_key = $2, source_content_type = $3 where id = $1`,
				id, storage.ClipAssetDir(id)+"/source.jpg", c.contentType)
		}
	}
	theirs := f.insertClip(other.ID, "theirs", "", "", 0, base)
	f.Exec(`update clip set source_key = $2, source_content_type = 'video/mp4' where id = $1`, theirs, put(theirs, "source.mp4", []byte("x")))

	res := spectest.Check(t, client.Get("/api/v1/me/clips/archive").Expect(t, 200), "downloadMyClipsArchive")
	if ct := res.Header.Get("Content-Type"); ct != "application/zip" {
		t.Fatalf("content type %q", ct)
	}
	if cc := res.Header.Get("Cache-Control"); cc != "no-store" || res.Header.Get("Vary") != "" {
		t.Fatalf("cache headers %q / vary %q", cc, res.Header.Get("Vary"))
	}
	date := time.Now().UTC().Format("2006-01-02")
	wantDisposition := `attachment; filename="funkbild-clips-` + date + `.zip"; filename*=UTF-8''funkbild-clips-` + date + `.zip`
	if got := res.Header.Get("Content-Disposition"); got != wantDisposition {
		t.Fatalf("disposition %q", got)
	}
	if res.ContentLength != -1 {
		t.Fatalf("archive has a Content-Length: %d", res.ContentLength)
	}

	zr, err := zip.NewReader(bytes.NewReader(res.Body), int64(len(res.Body)))
	if err != nil {
		t.Fatalf("invalid zip: %v", err)
	}
	want := []struct {
		name string
		data []byte
	}{
		{"001-First clip.mp4", files[0].data},
		{"003-a-b-c-d-e.png", big},
		{"005-" + ids[4] + ".bin", []byte("raw")},
		{"006-shot.webp", nil},
	}
	if len(zr.File) != len(want) {
		names := []string{}
		for _, file := range zr.File {
			names = append(names, file.Name)
		}
		t.Fatalf("entries %v", names)
	}
	for i, file := range zr.File {
		if file.Name != want[i].name {
			t.Fatalf("entry %d is %q, want %q", i, file.Name, want[i].name)
		}
		if file.Method != zip.Store || file.Flags&0x8 == 0 {
			t.Fatalf("entry %s: method %d flags %#x", file.Name, file.Method, file.Flags)
		}
		rc, err := file.Open()
		testutil.NoError(t, err)
		data, err := io.ReadAll(rc) // checks the CRC too
		rc.Close()
		if err != nil {
			t.Fatalf("read %s: %v", file.Name, err)
		}
		if !bytes.Equal(data, want[i].data) {
			t.Fatalf("entry %s: %d bytes, want %d", file.Name, len(data), len(want[i].data))
		}
	}

	// A user without clips gets an empty, valid archive.
	_, empty := f.NewUser(testutil.UserOptions{})
	res = spectest.Check(t, empty.Get("/api/v1/me/clips/archive").Expect(t, 200), "downloadMyClipsArchive")
	zr, err = zip.NewReader(bytes.NewReader(res.Body), int64(len(res.Body)))
	if err != nil || len(zr.File) != 0 {
		t.Fatalf("empty archive: %v, %d entries", err, len(zr.File))
	}

	spectest.Check(t, f.Client.Get("/api/v1/me/clips/archive").Expect(t, 401), "downloadMyClipsArchive")
	_, disabled := f.NewUser(testutil.UserOptions{Status: "disabled"})
	spectest.Check(t, disabled.Get("/api/v1/me/clips/archive").Expect(t, 403), "downloadMyClipsArchive")
}
