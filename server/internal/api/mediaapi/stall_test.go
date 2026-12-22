package mediaapi

import (
	"log/slog"
	"net"
	"net/http"
	"testing"

	"github.com/elster-works/funkbild/server/internal/httpx"
	"github.com/elster-works/funkbild/server/internal/httpx/httpxtest"
	"github.com/elster-works/funkbild/server/internal/testutil"
)

// TestRenditionStalledReaderIsCutOff: a client that requests a large
// rendition, whole or as a range, and stops reading is cut off once the
// write deadline passes; the handler returns and releases the open file.
func TestRenditionStalledReaderIsCutOff(t *testing.T) {
	f := newFixture(t, false)
	c := f.clip(clipRow{})
	f.put(f.storage.Clips, f.rendition(c.ID, "720p", true), pattern(8<<20))

	timeouts := httpxtest.Fast()
	handler := httpx.ObserveWithTimeouts(slog.New(slog.DiscardHandler), timeouts,
		testutil.Sessions(f.Pool).Attach(f.router))
	addr := httpxtest.Serve(t, handler)
	path := "/api/v1/clips/" + c.ID + "/media/renditions/720p"

	for _, tc := range []struct {
		name    string
		status  int
		headers []string
	}{
		{"whole", http.StatusOK, nil},
		{"range", http.StatusPartialContent, []string{"Range: bytes=1000-"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			httpxtest.CheckWriteStall(t, addr, "mediaapi.serveRanged", timeouts.WriteStall, func(conn net.Conn) {
				httpxtest.Request(t, conn, path, tc.status, tc.headers...)
			})
		})
	}
}
