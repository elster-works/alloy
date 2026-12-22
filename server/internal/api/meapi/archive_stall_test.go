package meapi_test

import (
	"bytes"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/elster-works/funkbild/server/internal/api/meapi"
	"github.com/elster-works/funkbild/server/internal/auth"
	"github.com/elster-works/funkbild/server/internal/httpx"
	"github.com/elster-works/funkbild/server/internal/httpx/httpxtest"
	"github.com/elster-works/funkbild/server/internal/logx"
	"github.com/elster-works/funkbild/server/internal/storage"
	"github.com/elster-works/funkbild/server/internal/testutil"
)

const archivePath = "/api/v1/me/clips/archive"

// archiveServer serves the fixture's routes over small socket buffers with
// the given deadlines, and returns its address and the cookie header of a
// user who owns one clip with a large source file.
func archiveServer(t *testing.T, timeouts httpx.Timeouts) (string, string) {
	t.Helper()
	f := newFixture(t, nil)
	user, _ := f.NewUser(testutil.UserOptions{})
	id := f.insertClip(user.ID, "big", "", "", 0, time.Now().Add(-time.Minute))
	key := storage.ClipAssetDir(id) + "/source.mp4"
	if _, err := f.storage.Clips.Put(key, bytes.NewReader(bytes.Repeat([]byte("archive!"), 1<<20))); err != nil {
		t.Fatal(err)
	}
	f.Exec(`update clip set source_key = $2, source_content_type = 'video/mp4' where id = $1`, id, key)
	handler := httpx.ObserveWithTimeouts(slog.New(slog.DiscardHandler), timeouts, f.Handler)
	addr := httpxtest.Serve(t, handler)
	return addr, "Cookie: " + testutil.SessionCookie(t, f.Pool, user.ID).String()
}

// TestArchiveStalledReaderIsCutOff: a client that starts the archive and
// stops reading is cut off once the write deadline passes; the handler
// returns, closing the source file it was streaming.
func TestArchiveStalledReaderIsCutOff(t *testing.T) {
	timeouts := httpxtest.Fast()
	addr, cookie := archiveServer(t, timeouts)
	const handlerFrame = "accounts.(*Service).WriteClipsArchive"
	httpxtest.CheckWriteStall(t, addr, handlerFrame, timeouts.WriteStall, func(conn net.Conn) {
		httpxtest.Request(t, conn, archivePath, http.StatusOK, cookie)
	})
}

// TestArchiveConcurrencyCap: one user may run MaxArchiveDownloadsPerUser
// archives at once; the next is refused with 429 and Retry-After until one
// ends.
func TestArchiveConcurrencyCap(t *testing.T) {
	timeouts := httpxtest.Fast()
	timeouts.WriteStall = time.Hour // the open downloads hold their slots
	addr, cookie := archiveServer(t, timeouts)

	var conns []net.Conn
	for range meapi.MaxArchiveDownloadsPerUser {
		conn := httpxtest.Dial(t, addr)
		httpxtest.Request(t, conn, archivePath, http.StatusOK, cookie)
		conns = append(conns, conn)
	}

	get := func() *http.Response {
		req, _ := http.NewRequest("GET", "http://"+addr+archivePath, nil)
		req.Header.Set("Cookie", strings.TrimPrefix(cookie, "Cookie: "))
		res, err := http.DefaultClient.Do(req)
		testutil.NoError(t, err)
		return res
	}
	res := get()
	body, err := io.ReadAll(res.Body)
	res.Body.Close()
	testutil.NoError(t, err)
	if res.StatusCode != http.StatusTooManyRequests || res.Header.Get("Retry-After") != "60" ||
		!strings.Contains(string(body), `"code":"rate_limited"`) {
		t.Fatalf("over the cap: %d Retry-After %q %s", res.StatusCode, res.Header.Get("Retry-After"), body)
	}

	// A client that hangs up frees its slot.
	conns[0].Close()
	testutil.Eventually(t, 5*time.Second, "a slot to free", func() (bool, string) {
		res := get()
		res.Body.Close()
		return res.StatusCode == http.StatusOK, res.Status
	})
}

// HEAD describes the archive without building it: it holds no slot, so it
// answers beside a full set of downloads, and it asks for no clip.
func TestArchiveHead(t *testing.T) {
	timeouts := httpxtest.Fast()
	timeouts.WriteStall = time.Hour // the open downloads hold their slots
	addr, cookie := archiveServer(t, timeouts)
	for range meapi.MaxArchiveDownloadsPerUser {
		httpxtest.Request(t, httpxtest.Dial(t, addr), archivePath, http.StatusOK, cookie)
	}
	for range meapi.MaxArchiveDownloadsPerUser + 1 {
		req, _ := http.NewRequest("HEAD", "http://"+addr+archivePath, nil)
		req.Header.Set("Cookie", strings.TrimPrefix(cookie, "Cookie: "))
		res, err := http.DefaultClient.Do(req)
		testutil.NoError(t, err)
		res.Body.Close()
		if res.StatusCode != http.StatusOK || res.Header.Get("Content-Type") != "application/zip" ||
			!strings.HasPrefix(res.Header.Get("Content-Disposition"), `attachment; filename="funkbild-clips-`) ||
			res.Header.Get("Cache-Control") != "no-store" {
			t.Fatalf("HEAD: %s %v", res.Status, res.Header)
		}
	}
}

// Reading any clip goes through Accounts, which is missing here.
func TestArchiveHeadReadsNothing(t *testing.T) {
	pool := testutil.DB(t)
	sessions := testutil.Sessions(pool)
	router := httpx.NewRouter("/api/v1")
	meapi.API{Sessions: sessions, RateLimits: auth.NewRateLimits(sessions), Log: logx.Discard()}.Register(router)
	site := testutil.ServeSite(t, pool, sessions.Attach(router))
	_, client := site.NewUser(testutil.UserOptions{})
	client.Do("HEAD", archivePath, nil).Expect(t, http.StatusOK)
}
