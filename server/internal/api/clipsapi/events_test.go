package clipsapi_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/elster-works/funkbild/server/internal/auth"
	"github.com/elster-works/funkbild/server/internal/clips"
	"github.com/elster-works/funkbild/server/internal/spectest"
	"github.com/elster-works/funkbild/server/internal/testutil"
)

const eventsPath = "/api/v1/me/clip-queue/events"

func TestStreamClipQueueEvents(t *testing.T) {
	const heartbeat = 300 * time.Millisecond
	f := newFixtureWith(t, heartbeat)
	user, client := f.NewUser(testutil.UserOptions{})
	active := f.clip(clipSeed{Author: user.ID, Status: clips.StatusProcessing, Title: "active"})
	recent := f.clip(clipSeed{Author: user.ID, Title: "recent"})
	f.clip(clipSeed{Author: user.ID, Title: "dismissed", Dismissed: true})

	s := client.OpenStream(t, eventsPath)
	for name, want := range map[string]string{
		"Content-Type":      "text/event-stream",
		"Cache-Control":     "no-cache, no-transform",
		"X-Accel-Buffering": "no",
		"Content-Encoding":  "identity",
	} {
		if got := s.Response.Header.Get(name); got != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}

	snapshot := s.Next(t, 2*time.Second)
	if snapshot.Name != "snapshot" {
		t.Fatalf("first event %q", snapshot.Name)
	}
	spectest.Check(t, &testutil.Response{Response: s.Response, Body: []byte(snapshot.Raw)}, "streamClipQueueEvents")
	var rows []clips.QueueClip
	if err := json.Unmarshal([]byte(snapshot.Data), &rows); err != nil {
		t.Fatalf("snapshot data %q: %v", snapshot.Data, err)
	}
	if len(rows) != 2 || rows[0].ID != active || rows[1].ID != recent {
		t.Fatalf("snapshot = %+v", rows)
	}

	f.hub.PublishUpsert(context.Background(), user.ID, recent)
	upsert := s.Next(t, 2*time.Second)
	var up struct {
		Type string          `json:"type"`
		Clip clips.QueueClip `json:"clip"`
	}
	if err := json.Unmarshal([]byte(upsert.Data), &up); err != nil || upsert.Name != "upsert" ||
		up.Type != "upsert" || up.Clip.ID != recent || up.Clip.Title != "recent" {
		t.Fatalf("upsert event %+v (%v)", upsert, err)
	}

	for _, n := range []int{0, 42} {
		f.hub.PublishProgress(user.ID, active, n)
		progress := s.Next(t, 2*time.Second)
		if progress.Name != "progress" ||
			progress.Data != fmt.Sprintf(`{"type":"progress","id":%q,"encodeProgress":%d}`, active, n) {
			t.Fatalf("progress event %+v", progress)
		}
	}

	f.hub.PublishRemove(user.ID, recent)
	remove := s.Next(t, 2*time.Second)
	if remove.Name != "remove" || remove.Data != fmt.Sprintf(`{"type":"remove","id":%q}`, recent) {
		t.Fatalf("remove event %+v", remove)
	}

	start := time.Now()
	hb := s.Next(t, 3*heartbeat)
	if hb.Name != "heartbeat" || hb.Data != "" || hb.Raw != "event: heartbeat\ndata: \n\n" {
		t.Fatalf("heartbeat %+v", hb)
	}
	if waited := time.Since(start); waited < heartbeat/2 {
		t.Fatalf("heartbeat after %v", waited)
	}

	// Revoking the session ends the stream at the next check.
	f.Exec(`delete from auth_session where user_id = $1`, user.ID)
	s.ExpectEnd(t, 4*heartbeat)
}

func TestStreamClipQueueEventsEnds(t *testing.T) {
	f := newFixtureWith(t, time.Hour)
	user, client := f.NewUser(testutil.UserOptions{})
	_, disabledClient := f.NewUser(testutil.UserOptions{Status: "disabled"})

	spectest.CheckError(t, f.NewBrowser().Get(eventsPath), "streamClipQueueEvents", 401, "unauthorized")
	spectest.CheckError(t, disabledClient.Get(eventsPath), "streamClipQueueEvents", 403, "forbidden")

	// A client that goes away releases its subscription: publishing to the
	// user stops reading the database once nobody listens.
	s := client.OpenStream(t, eventsPath)
	s.Next(t, 2*time.Second)
	clipID := f.clip(clipSeed{Author: user.ID})
	if n := f.statements(func() { f.hub.PublishUpsert(context.Background(), user.ID, clipID) }); n != 1 {
		t.Fatalf("publish with a listener ran %d statements", n)
	}
	s.Next(t, 2*time.Second)
	s.Close()
	testutil.Eventually(t, 2*time.Second, "the subscription to close", func() (bool, string) {
		n := f.statements(func() { f.hub.PublishUpsert(context.Background(), user.ID, clipID) })
		return n == 0, fmt.Sprintf("publish still ran %d statements", n)
	})

	// Server shutdown ends open streams.
	s = client.OpenStream(t, eventsPath)
	s.Next(t, 2*time.Second)
	close(f.shutdown)
	s.ExpectEnd(t, 2*time.Second)
}

// A stream ends once its caller could no longer read the snapshot, not only when
// the session is gone. Members keep their session when a group changes.
func TestStreamEndsWithPermission(t *testing.T) {
	const heartbeat = 100 * time.Millisecond
	f := newFixtureWith(t, heartbeat)
	f.Exec(`insert into permission_group (slug, name, permissions) values
		('reader', 'reader', array['clips:read']), ('uploader', 'uploader', array['clips:upload_draft']), ('profile', 'profile', array['profile:write'])`)
	leave := func(userID, slug string) {
		f.Exec(`delete from user_group where user_id = $1 and group_id = (select id from permission_group where slug = $2)`, userID, slug)
	}
	perms := []string{auth.PermClipsRead, auth.PermClipsUploadDraft}
	for name, signIn := range map[string]func(userID string) *testutil.Client{
		"browser": f.SignedIn,
		"device token": func(id string) *testutil.Client {
			return f.Client.Native(testutil.DeviceToken(t, f.Pool, id, perms...))
		},
		"API token": func(id string) *testutil.Client { return f.Client.Native(testutil.APIToken(t, f.Pool, id, perms...)) },
	} {
		t.Run(name, func(t *testing.T) {
			user := testutil.CreateUser(t, f.Pool, testutil.UserOptions{Groups: []string{"reader", "uploader", "profile"}})
			client := signIn(user.ID)
			s := client.OpenStream(t, eventsPath)
			s.Next(t, 2*time.Second)

			// Either permission opens the stream, so either keeps it open.
			leave(user.ID, "reader")
			for range 3 {
				if e := s.Next(t, 2*time.Second); e.Name != "heartbeat" {
					t.Fatalf("event %+v", e)
				}
			}
			leave(user.ID, "uploader")
			s.ExpectEnd(t, 2*time.Second)
			spectest.CheckError(t, client.Get(eventsPath), "streamClipQueueEvents", 403, "forbidden")
		})
	}
}

// HEAD answers what GET would send first, without an open stream behind it.
func TestStreamHead(t *testing.T) {
	f := newFixtureOpts(t, fixtureOptions{heartbeat: time.Hour, maxStreams: 1})
	_, client := f.NewUser(testutil.UserOptions{})
	s := client.OpenStream(t, eventsPath)
	s.Next(t, 2*time.Second)
	res := spectest.Check(t, client.Do("HEAD", eventsPath, nil).Expect(t, 200), "streamClipQueueEvents")
	for _, name := range []string{"Content-Type", "Cache-Control", "X-Accel-Buffering", "Content-Encoding"} {
		if got, want := res.Header.Get(name), s.Response.Header.Get(name); got != want {
			t.Errorf("%s = %q, GET sends %q", name, got, want)
		}
	}
}

// TestIdleStreamMemory measures what one idle stream costs the process:
// heap and goroutine stacks, server and (minimal, raw TCP) client together.
func TestIdleStreamMemory(t *testing.T) {
	if testing.Short() {
		t.Skip("memory measurement")
	}
	const streams = 300
	f := newFixtureOpts(t, fixtureOptions{heartbeat: time.Hour, maxStreams: streams + 1})
	user := testutil.CreateUser(t, f.Pool, testutil.UserOptions{})
	cookie := testutil.SessionCookie(t, f.Pool, user.ID)
	for range 5 {
		f.clip(clipSeed{Author: user.ID, Status: clips.StatusProcessing})
	}
	addr := strings.TrimPrefix(f.Client.BaseURL, "http://")
	request := "GET " + eventsPath + " HTTP/1.1\r\nHost: " + addr + "\r\nCookie: " + cookie.String() + "\r\n\r\n"
	open := func() net.Conn {
		conn, err := net.Dial("tcp", addr)
		testutil.NoError(t, err)
		if _, err := io.WriteString(conn, request); err != nil {
			t.Fatal(err)
		}
		// Read through the end of the snapshot frame.
		buf := make([]byte, 64<<10)
		var got []byte
		for !strings.Contains(string(got), "event: snapshot\ndata: ") || !strings.HasSuffix(string(got), "\n\n\r\n") && !strings.HasSuffix(string(got), "\n\n") {
			n, err := conn.Read(buf)
			if err != nil {
				t.Fatalf("read snapshot: %v (%q)", err, got)
			}
			got = append(got, buf[:n]...)
		}
		return conn
	}
	open().Close() // warm up pools and lazy initialization

	measure := func() uint64 {
		var m runtime.MemStats
		for range 4 {
			runtime.GC()
		}
		runtime.ReadMemStats(&m)
		t.Logf("heap %d stack %d goroutines %d", m.HeapInuse, m.StackInuse, runtime.NumGoroutine())
		return m.HeapInuse + m.StackInuse
	}
	before := measure()
	conns := make([]net.Conn, streams)
	for i := range conns {
		conns[i] = open()
	}
	after := measure()
	for _, c := range conns {
		c.Close()
	}
	perStream := (int64(after) - int64(before)) / streams
	t.Logf("idle event stream: ~%d bytes each (heap+stack, %d streams)", perStream, streams)
	if perStream > 64<<10 {
		t.Errorf("idle stream costs %d bytes, want under 64 KiB", perStream)
	}
}

func TestGetMyClipQueue(t *testing.T) {
	f := newFixtureWith(t, time.Hour)
	user, client := f.NewUser(testutil.UserOptions{})
	_, disabledClient := f.NewUser(testutil.UserOptions{Status: "disabled"})
	active := f.clip(clipSeed{Author: user.ID, Status: clips.StatusProcessing, Title: "encoding"})
	f.rendition(active, "720p60", true)

	res := spectest.Check(t, client.Get("/api/v1/me/clip-queue").Expect(t, 200), "getMyClipQueue")
	var out struct {
		Items []clips.QueueClip `json:"items"`
	}
	res.JSON(t, &out)
	if len(out.Items) != 1 || out.Items[0].ID != active || out.Items[0].MediaKind != "video" || out.Items[0].RenditionCount != 1 {
		t.Fatalf("queue snapshot = %+v", out.Items)
	}

	spectest.CheckError(t, f.NewBrowser().Get("/api/v1/me/clip-queue"), "getMyClipQueue", 401, "unauthorized")
	spectest.CheckError(t, disabledClient.Get("/api/v1/me/clip-queue"), "getMyClipQueue", 403, "forbidden")
}
