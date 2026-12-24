package uploadsapi

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"testing"
	"time"

	"github.com/elster-works/funkbild/server/internal/httpx"
	"github.com/elster-works/funkbild/server/internal/httpx/httpxtest"
	"github.com/elster-works/funkbild/server/internal/testutil"
)

// TestUploadPartDeadlines: a part upload runs under the minimum-progress
// rule, not the fixed body deadline: one that keeps sending above the rate
// completes however long it takes, one that stops is answered 408 once the
// stall window passes, and the part can then be sent again.
func TestUploadPartDeadlines(t *testing.T) {
	f := setup(t)
	user, client := f.NewUser(testutil.UserOptions{})
	cookie := "Cookie: " + testutil.SessionCookie(t, f.Pool, user.ID).String()
	timeouts := httpxtest.Fast()
	// Allow for scheduling delays between writes on busy runners. The
	// three-second retry still needs multiple deadline extensions.
	timeouts.BodyStall = time.Second
	addr := httpxtest.Serve(t, httpx.ObserveWithTimeouts(slog.New(slog.DiscardHandler), timeouts, f.Handler))

	const size = 64 << 10
	// sendPart sends the head, then the body in 2 KiB pieces every gap,
	// stopping after stopAfter bytes, and returns the status.
	sendPart := func(clipID string, gap time.Duration, stopAfter int) int {
		t.Helper()
		conn, err := net.Dial("tcp", addr)
		testutil.NoError(t, err)
		defer conn.Close()
		head := fmt.Sprintf("PUT /api/v1/clips/%s/upload/parts/1 HTTP/1.1\r\nHost: test\r\n%s\r\n"+
			"Sec-Fetch-Site: same-origin\r\nContent-Type: application/octet-stream\r\nContent-Length: %d\r\n\r\n",
			clipID, cookie, size)
		if _, err := io.WriteString(conn, head); err != nil {
			t.Fatal(err)
		}
		go func() {
			piece := bytes.Repeat([]byte{0x42}, 2<<10)
			for sent := 0; sent < stopAfter; sent += len(piece) {
				if _, err := conn.Write(piece); err != nil {
					return
				}
				time.Sleep(gap)
			}
		}()
		conn.SetReadDeadline(time.Now().Add(30 * time.Second)) //nolint:errcheck
		res, err := http.ReadResponse(bufio.NewReader(conn), nil)
		if err != nil {
			t.Fatalf("read response: %v", err)
		}
		res.Body.Close()
		return res.StatusCode
	}

	stalled := createOK(t, client, videoBody(size))
	start := time.Now()
	if status := sendPart(stalled, 10*time.Millisecond, 8<<10); status != http.StatusRequestTimeout {
		t.Fatalf("stalled part: status %d, want 408", status)
	}
	if elapsed := time.Since(start); elapsed < timeouts.BodyStall || elapsed > timeouts.BodyStall+3*time.Second {
		t.Errorf("stalled part cut off after %s", elapsed)
	}
	// Retry the interrupted part at 20 KiB/s, above the 1 KiB/s minimum.
	start = time.Now()
	if status := sendPart(stalled, 100*time.Millisecond, size); status != http.StatusNoContent {
		t.Fatalf("slow honest part: status %d, want 204", status)
	}
	if elapsed := time.Since(start); elapsed < max(5*timeouts.Body, 2*timeouts.BodyStall) {
		t.Errorf("the slow part took only %s; it should outlast both deadlines", elapsed)
	}
	client.Do("POST", "/api/v1/clips/"+stalled+"/upload/complete", nil).Expect(t, http.StatusNoContent)
}
