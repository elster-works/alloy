package clipsapi_test

import (
	"fmt"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/elster-works/funkbild/server/internal/clips"
	"github.com/elster-works/funkbild/server/internal/httpx/httpxtest"
	"github.com/elster-works/funkbild/server/internal/testutil"
)

// streamFrame matches the handler's own frame, not its watcher goroutine's.
const streamFrame = "clipsapi.(*API).streamClipQueueEvents("

// TestStreamStalledReaderIsCutOff: a client that opens the stream and stops
// reading is cut off when a write does not get through within the write
// deadline; the handler returns and its descriptors are released.
func TestStreamStalledReaderIsCutOff(t *testing.T) {
	timeouts := httpxtest.Fast()
	f := newFixtureOpts(t, fixtureOptions{heartbeat: time.Hour, timeouts: &timeouts})
	user := testutil.CreateUser(t, f.Pool, testutil.UserOptions{})
	// A snapshot far larger than the socket buffers, so its write blocks.
	for i := range 150 {
		f.clip(clipSeed{Author: user.ID, Status: clips.StatusProcessing,
			Title: fmt.Sprintf("%03d %s", i, strings.Repeat("long title ", 9))})
	}
	addr := httpxtest.Serve(t, f.Handler)
	cookie := "Cookie: " + testutil.SessionCookie(t, f.Pool, user.ID).String()
	httpxtest.CheckWriteStall(t, addr, streamFrame, timeouts.WriteStall, func(conn net.Conn) {
		httpxtest.Request(t, conn, eventsPath, http.StatusOK, cookie)
	})
}

// TestStreamDroppedSubscriptionEndsBlockedWrite: when the hub drops a
// subscriber that fell behind because its client stopped reading, the
// write it is blocked in ends at once, without waiting for the deadline.
func TestStreamDroppedSubscriptionEndsBlockedWrite(t *testing.T) {
	timeouts := httpxtest.Fast()
	timeouts.WriteStall = time.Hour
	f := newFixtureOpts(t, fixtureOptions{heartbeat: time.Hour, timeouts: &timeouts})
	user := testutil.CreateUser(t, f.Pool, testutil.UserOptions{})
	addr := httpxtest.Serve(t, f.Handler)

	cookie := "Cookie: " + testutil.SessionCookie(t, f.Pool, user.ID).String()
	httpxtest.Request(t, httpxtest.Dial(t, addr), eventsPath, http.StatusOK, cookie)
	testutil.Eventually(t, 5*time.Second, "the stream to subscribe", func() (bool, string) {
		return httpxtest.Goroutines(streamFrame) > 0, ""
	})
	// Fill the socket buffers until the handler blocks in a write, a few
	// events at a time so its queue stays short of the drop.
	const clipID = "00000000-0000-0000-0000-000000000000"
	testutil.Eventually(t, 5*time.Second, "the stream to block writing", func() (bool, string) {
		for i := range 8 {
			f.hub.PublishProgress(user.ID, clipID, i)
		}
		time.Sleep(time.Millisecond)
		return httpxtest.Goroutines(streamFrame, "waitWrite") > 0, ""
	})
	// Now overflow its queue: the hub drops it.
	start := time.Now()
	for i := range clips.SubscriberBuffer + 1 {
		f.hub.PublishProgress(user.ID, clipID, i%100)
	}
	testutil.Eventually(t, 3*time.Second, "the stream handler to return", func() (bool, string) {
		n := httpxtest.Goroutines(streamFrame)
		return n == 0, fmt.Sprintf("%d streams running", n)
	})
	t.Logf("the dropped stream ended %s after publishing began", time.Since(start).Round(time.Millisecond))
}

// TestStreamConcurrencyCap: a user may hold the configured number of open
// streams; the next is refused with 429 rate_limited and Retry-After, while
// other users are unaffected.
func TestStreamConcurrencyCap(t *testing.T) {
	timeouts := httpxtest.Fast()
	timeouts.WriteStall = time.Hour
	f := newFixtureOpts(t, fixtureOptions{heartbeat: time.Hour, maxStreams: 2, timeouts: &timeouts})
	_, client := f.NewUser(testutil.UserOptions{})
	_, otherClient := f.NewUser(testutil.UserOptions{})

	first := client.OpenStream(t, eventsPath)
	first.Next(t, 2*time.Second)
	second := client.OpenStream(t, eventsPath)
	second.Next(t, 2*time.Second)

	res := client.Get(eventsPath)
	if res.StatusCode != http.StatusTooManyRequests || res.Header.Get("Retry-After") != "30" || res.ErrorCode() != "rate_limited" {
		t.Fatalf("over the cap: %d Retry-After %q %s", res.StatusCode, res.Header.Get("Retry-After"), res.Body)
	}
	other := otherClient.OpenStream(t, eventsPath)
	other.Next(t, 2*time.Second)

	// Closing a stream frees its slot.
	first.Close()
	testutil.Eventually(t, 5*time.Second, "the slot to free", func() (bool, string) {
		n := httpxtest.Goroutines(streamFrame)
		return n == 2, fmt.Sprintf("%d streams open", n)
	})
	third := client.OpenStream(t, eventsPath)
	third.Next(t, 2*time.Second)
}
