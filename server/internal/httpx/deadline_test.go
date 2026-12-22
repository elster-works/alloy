package httpx_test

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/elster-works/funkbild/server/internal/httpx"
	"github.com/elster-works/funkbild/server/internal/httpx/httpxtest"
	"github.com/elster-works/funkbild/server/internal/testutil"
)

// handlerResult is what a test route saw: the bytes it read and the error
// it ended with.
type handlerResult struct {
	read int64
	err  error
}

type bodyServer struct {
	addr    string
	logs    *httpxtest.SyncBuffer
	results chan handlerResult
}

// newBodyServer serves a default-limit route and an upload route that read
// their whole body, behind Observe with fast deadlines.
func newBodyServer(t *testing.T, timeouts httpx.Timeouts) *bodyServer {
	t.Helper()
	s := &bodyServer{logs: &httpxtest.SyncBuffer{}, results: make(chan handlerResult, 4)}
	read := func(w http.ResponseWriter, r *http.Request) error {
		n, err := io.Copy(io.Discard, r.Body)
		s.results <- handlerResult{read: n, err: err}
		if err != nil {
			return err
		}
		return httpx.NoContent(w)
	}
	router := httpx.NewRouter("/api/v1")
	router.Handle("postSmall", "POST", "/small", read)
	router.Handle("putUpload", "PUT", "/upload", read, httpx.MaxBody(32<<20))
	// Reads its body, then works for longer than the body deadline: the
	// cleared deadline must not cancel it.
	router.Handle("postSlowHandler", "POST", "/slow-handler", func(w http.ResponseWriter, r *http.Request) error {
		var body struct{ N int }
		if err := httpx.DecodeJSON(r, &body); err != nil {
			return err
		}
		select {
		case <-time.After(3 * timeouts.Body):
		case <-r.Context().Done():
			s.results <- handlerResult{err: r.Context().Err()}
			return r.Context().Err()
		}
		s.results <- handlerResult{read: int64(body.N)}
		return httpx.OK(w, body)
	})
	log := slog.New(slog.NewTextHandler(s.logs, nil))
	s.addr = httpxtest.Serve(t, httpx.ObserveWithTimeouts(log, timeouts, httpx.CORS(nil, router)))
	return s
}

func (s *bodyServer) result(t *testing.T, within time.Duration) handlerResult {
	t.Helper()
	select {
	case res := <-s.results:
		return res
	case <-time.After(within):
		t.Fatalf("handler did not return within %s", within)
		return handlerResult{}
	}
}

func (s *bodyServer) noErrorLogs(t *testing.T) {
	t.Helper()
	if logs := s.logs.String(); strings.Contains(logs, "level=ERROR") {
		t.Errorf("a stalled client was logged as a server error:\n%s", logs)
	}
}

// sendHead opens a connection and sends a request head declaring length
// body bytes.
func sendHead(t *testing.T, addr, method, path string, length int) net.Conn {
	t.Helper()
	conn, err := net.Dial("tcp", addr)
	testutil.NoError(t, err)
	t.Cleanup(func() { conn.Close() })
	head := fmt.Sprintf("%s %s HTTP/1.1\r\nHost: test\r\nContent-Type: application/json\r\nContent-Length: %d\r\n\r\n", method, path, length)
	if _, err := io.WriteString(conn, head); err != nil {
		t.Fatal(err)
	}
	return conn
}

func readResponse(t *testing.T, conn net.Conn, within time.Duration) *http.Response {
	t.Helper()
	conn.SetReadDeadline(time.Now().Add(within)) //nolint:errcheck
	res, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		t.Fatalf("read response: %v", err)
	}
	io.Copy(io.Discard, res.Body) //nolint:errcheck
	res.Body.Close()
	return res
}

// TestBodyDeadlineCutsOffStalledClients: a client that sends its headers and
// then stops, or trickles below the rate, is answered 408 once the deadline
// passes; the handler returns, and nothing is logged as a server error.
func TestBodyDeadlineCutsOffStalledClients(t *testing.T) {
	timeouts := httpxtest.Fast()
	cases := []struct {
		name   string
		method string
		path   string
		send   func(conn net.Conn) error
		// cutoff is when the server should give up, give or take.
		cutoff time.Duration
	}{
		{
			name: "default body, headers only", method: "POST", path: "/api/v1/small",
			send:   func(net.Conn) error { return nil },
			cutoff: timeouts.Body,
		},
		{
			name: "default body, part then nothing", method: "POST", path: "/api/v1/small",
			send: func(conn net.Conn) error {
				_, err := io.WriteString(conn, `{"n":`)
				return err
			},
			cutoff: timeouts.Body,
		},
		{
			name: "default body, trickled", method: "POST", path: "/api/v1/small",
			send: func(conn net.Conn) error {
				// A byte every 50 ms keeps a per-read idle timeout alive
				// forever; the fixed deadline does not move.
				for range 40 {
					if _, err := conn.Write([]byte(" ")); err != nil {
						return nil // cut off, as wanted
					}
					time.Sleep(50 * time.Millisecond)
				}
				return nil
			},
			cutoff: timeouts.Body,
		},
		{
			name: "upload, headers only", method: "PUT", path: "/api/v1/upload",
			send:   func(net.Conn) error { return nil },
			cutoff: timeouts.BodyStall,
		},
		{
			name: "upload, trickled below the minimum rate", method: "PUT", path: "/api/v1/upload",
			send: func(conn net.Conn) error {
				// 100 bytes every 50 ms is 2 KB/s; the rule wants 1 KiB
				// every 300 ms, 3.4 KB/s.
				chunk := bytes.Repeat([]byte{'x'}, 100)
				for range 60 {
					if _, err := conn.Write(chunk); err != nil {
						return nil
					}
					time.Sleep(50 * time.Millisecond)
				}
				return nil
			},
			// Steps reached before the trickle falls behind push the
			// deadline out a little.
			cutoff: 2 * timeouts.BodyStall,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := newBodyServer(t, timeouts)
			start := time.Now()
			conn := sendHead(t, s.addr, tc.method, tc.path, 1<<20)
			go tc.send(conn) //nolint:errcheck
			res := readResponse(t, conn, tc.cutoff+5*time.Second)
			elapsed := time.Since(start)
			if res.StatusCode != http.StatusRequestTimeout {
				t.Fatalf("status %d, want 408", res.StatusCode)
			}
			if !res.Close {
				t.Errorf("no Connection: close on the 408")
			}
			if elapsed < tc.cutoff/2 || elapsed > tc.cutoff+3*time.Second {
				t.Errorf("cut off after %s, want about %s", elapsed, tc.cutoff)
			}
			got := s.result(t, time.Second)
			if !httpx.IsTimeout(got.err) {
				t.Errorf("handler ended with %v, want a deadline error", got.err)
			}
			// The connection is closed after the 408.
			conn.SetReadDeadline(time.Now().Add(2 * time.Second)) //nolint:errcheck
			if _, err := conn.Read(make([]byte, 1)); err == nil || httpx.IsTimeout(err) {
				t.Errorf("connection still open after the 408: %v", err)
			}
			s.noErrorLogs(t)
		})
	}
}

// TestBodyDeadlineHonestSlowUpload: an upload that keeps above the minimum
// rate completes, however long it takes in total.
func TestBodyDeadlineHonestSlowUpload(t *testing.T) {
	timeouts := httpxtest.Fast()
	s := newBodyServer(t, timeouts)
	const total = 96 << 10
	conn := sendHead(t, s.addr, "PUT", "/api/v1/upload", total)
	start := time.Now()
	go func() {
		// 2 KiB every 100 ms: 20 KB/s, above the 3.4 KB/s rule, with each
		// step of 1 KiB arriving well within the 300 ms stall window. The
		// whole body takes about 4.8 s, sixteen times the fixed deadline.
		chunk := bytes.Repeat([]byte{'u'}, 2<<10)
		for sent := 0; sent < total; sent += len(chunk) {
			if _, err := conn.Write(chunk); err != nil {
				return
			}
			time.Sleep(100 * time.Millisecond)
		}
	}()
	res := readResponse(t, conn, 30*time.Second)
	if res.StatusCode != http.StatusNoContent {
		t.Fatalf("status %d, want 204", res.StatusCode)
	}
	got := s.result(t, time.Second)
	if got.err != nil || got.read != total {
		t.Fatalf("handler read %d bytes, err %v; want %d", got.read, got.err, total)
	}
	if elapsed := time.Since(start); elapsed < 10*timeouts.BodyStall {
		t.Errorf("upload took only %s; the test should outlast the deadlines", elapsed)
	}
	s.noErrorLogs(t)
}

// TestBodyDeadlineClearedAtEOF: once the body is read, the deadline must not
// fire under a handler that keeps working; net/http's background read would
// otherwise cancel the request.
func TestBodyDeadlineClearedAtEOF(t *testing.T) {
	timeouts := httpxtest.Fast()
	s := newBodyServer(t, timeouts)
	body := `{"N":7}`
	conn := sendHead(t, s.addr, "POST", "/api/v1/slow-handler", len(body))
	if _, err := io.WriteString(conn, body); err != nil {
		t.Fatal(err)
	}
	res := readResponse(t, conn, 10*time.Second)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("status %d, want 200", res.StatusCode)
	}
	if got := s.result(t, time.Second); got.err != nil || got.read != 7 {
		t.Fatalf("handler result %+v", got)
	}
}

// fileServer serves one large file through httpx.Copy and reports how each
// copy ended.
type fileServer struct {
	addr   string
	path   string
	size   int64
	copies chan error
}

func newFileServer(t *testing.T, timeouts httpx.Timeouts, size int64) *fileServer {
	t.Helper()
	f := &fileServer{size: size, copies: make(chan error, 8)}
	f.path = filepath.Join(t.TempDir(), "file.bin")
	testutil.NoError(t, os.WriteFile(f.path, bytes.Repeat([]byte("0123456789abcdef"), int(size/16)), 0o644))
	router := httpx.NewRouter("/api/v1")
	router.Handle("getFile", "GET", "/file", func(w http.ResponseWriter, r *http.Request) error {
		file, err := os.Open(f.path)
		if err != nil {
			return err
		}
		defer file.Close()
		w.Header().Set("Content-Length", strconv.FormatInt(f.size, 10))
		w.Header().Set("Content-Type", "application/octet-stream")
		w.WriteHeader(http.StatusOK)
		_, err = httpx.Copy(w, r, file, f.size)
		f.copies <- err
		return nil
	})
	router.Handle("getPing", "GET", "/ping", func(w http.ResponseWriter, r *http.Request) error {
		return httpx.OK(w, map[string]string{"pong": strings.Repeat("p", 64<<10)})
	})
	log := slog.New(slog.DiscardHandler)
	f.addr = httpxtest.Serve(t, httpx.ObserveWithTimeouts(log, timeouts, httpx.CORS(nil, router)))
	return f
}

// TestCopyCutsOffStalledReader: a client that takes the headers of a large
// file and stops reading is cut off once the write deadline passes; the
// handler returns and its goroutine and descriptors are released.
func TestCopyCutsOffStalledReader(t *testing.T) {
	timeouts := httpxtest.Fast()
	f := newFileServer(t, timeouts, 32<<20)
	httpxtest.CheckWriteStall(t, f.addr, "net/http.(*conn).serve", timeouts.WriteStall, func(conn net.Conn) {
		httpxtest.Request(t, conn, "/api/v1/file", http.StatusOK)
		select {
		case err := <-f.copies:
			if !httpx.IsTimeout(err) {
				t.Fatalf("copy ended with %v, want a deadline error", err)
			}
		case <-time.After(timeouts.WriteStall + 5*time.Second):
			t.Fatal("the copy to a stalled reader never ended")
		}
	})
}

// TestCopyCompletesAndKeepsConnectionUsable: a reader that keeps up gets the
// whole file across many deadline pieces, and the rolling deadline left on
// the keep-alive connection does not fail a later request on it (net/http
// clears it after each response; this guards that assumption).
func TestCopyCompletesAndKeepsConnectionUsable(t *testing.T) {
	timeouts := httpxtest.Fast()
	f := newFileServer(t, timeouts, 4<<20)
	client := &http.Client{Transport: &http.Transport{MaxIdleConnsPerHost: 1}}
	t.Cleanup(client.CloseIdleConnections)
	base := "http://" + f.addr

	res, err := client.Get(base + "/api/v1/file")
	testutil.NoError(t, err)
	data, err := io.ReadAll(res.Body)
	res.Body.Close()
	if err != nil || int64(len(data)) != f.size {
		t.Fatalf("read %d bytes, err %v; want %d", len(data), err, f.size)
	}
	if err := <-f.copies; err != nil {
		t.Fatalf("copy: %v", err)
	}

	// Past the file's last write deadline, the same connection serves a
	// response larger than the socket buffers.
	time.Sleep(2 * timeouts.WriteStall)
	reused := false
	ctx := httptrace.WithClientTrace(context.Background(), &httptrace.ClientTrace{
		GotConn: func(info httptrace.GotConnInfo) { reused = info.Reused },
	})
	req, _ := http.NewRequestWithContext(ctx, "GET", base+"/api/v1/ping", nil)
	res, err = client.Do(req)
	if err != nil {
		t.Fatalf("second request on the connection: %v", err)
	}
	body, err := io.ReadAll(res.Body)
	res.Body.Close()
	if err != nil || res.StatusCode != 200 || len(body) < 64<<10 {
		t.Fatalf("second response %d, %d bytes, err %v", res.StatusCode, len(body), err)
	}
	if !reused {
		t.Errorf("the second request did not reuse the connection; the test proves nothing")
	}
}

// TestStreamStopEndsBlockedWrite: Stop from another goroutine ends a write
// blocked on a client that stopped reading, without waiting for the write
// deadline.
func TestStreamStopEndsBlockedWrite(t *testing.T) {
	timeouts := httpxtest.Fast()
	timeouts.WriteStall = time.Hour
	stop := make(chan struct{})
	ended := make(chan error, 1)
	router := httpx.NewRouter("/api/v1")
	router.Handle("getStream", "GET", "/stream", func(w http.ResponseWriter, r *http.Request) error {
		stream := httpx.NewStream(w, r)
		done := make(chan struct{})
		defer close(done)
		go func() {
			select {
			case <-stop:
				stream.Stop()
			case <-done:
			}
		}()
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		chunk := bytes.Repeat([]byte("data: x\n\n"), 1<<10)
		for {
			if err := stream.WriteFlush(chunk); err != nil {
				ended <- err
				return nil
			}
		}
	})
	addr := httpxtest.Serve(t, httpx.ObserveWithTimeouts(slog.New(slog.DiscardHandler), timeouts, router))
	conn := httpxtest.Dial(t, addr)
	httpxtest.Request(t, conn, "/api/v1/stream", http.StatusOK)
	testutil.Eventually(t, 5*time.Second, "the stream to block writing", func() (bool, string) {
		return httpxtest.Goroutines("httpx.(*Stream).WriteFlush", "waitWrite") > 0, ""
	})
	select {
	case err := <-ended:
		t.Fatalf("the stream ended before Stop: %v", err)
	default:
	}
	close(stop)
	select {
	case err := <-ended:
		if !httpx.IsTimeout(err) && !errors.Is(err, httpx.ErrStreamStopped) {
			t.Errorf("stream ended with %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Stop did not end the blocked write")
	}
}

func TestConcurrencyLimiter(t *testing.T) {
	limiter := httpx.NewConcurrencyLimiter(2, 30)
	release := make(chan struct{})
	entered := make(chan struct{}, 8)
	router := httpx.NewRouter("/api/v1")
	router.Handle("getHold", "GET", "/hold", func(w http.ResponseWriter, r *http.Request) error {
		entered <- struct{}{}
		<-release
		return httpx.NoContent(w)
	}, httpx.Use(limiter.Limit(func(r *http.Request) string { return r.Header.Get("X-User") })))

	do := func(user string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest("GET", "/api/v1/hold", nil)
		req.Header.Set("X-User", user)
		router.ServeHTTP(rec, req)
		return rec
	}
	var wg sync.WaitGroup
	for range 2 {
		wg.Go(func() { do("a") })
		<-entered
	}
	if rec := do("a"); rec.Code != 429 || rec.Header().Get("Retry-After") != "30" || !strings.Contains(rec.Body.String(), `"rate_limited"`) {
		t.Fatalf("third stream: %d %q %s", rec.Code, rec.Header().Get("Retry-After"), rec.Body)
	}
	// Another user, and requests without a key, are not affected.
	wg.Go(func() { do("b") })
	<-entered
	wg.Go(func() { do("") })
	<-entered
	if limiter.Open("a") != 2 || limiter.Open("b") != 1 {
		t.Fatalf("open a=%d b=%d", limiter.Open("a"), limiter.Open("b"))
	}
	close(release)
	wg.Wait()
	if limiter.Open("a") != 0 {
		t.Fatalf("slots not released: %d", limiter.Open("a"))
	}
	if rec := do("a"); rec.Code != 204 {
		t.Fatalf("after release: %d", rec.Code)
	}
}

// TestVaryOrigin: every response carries Vary: Origin, whether or not the
// request had an Origin header, and only trusted origins get the CORS
// grant.
func TestVaryOrigin(t *testing.T) {
	router := httpx.NewRouter("/api/v1")
	router.Handle("getPrivate", "GET", "/private", func(w http.ResponseWriter, r *http.Request) error {
		return httpx.OK(w, map[string]string{})
	})
	router.Handle("getPublic", "GET", "/public", func(w http.ResponseWriter, r *http.Request) error {
		w.Header().Set("Cache-Control", "public, no-cache")
		return httpx.NoContent(w)
	})
	router.Fallback(func(w http.ResponseWriter, r *http.Request) error {
		w.WriteHeader(http.StatusOK)
		return nil
	})
	handler := httpx.ObserveWithTimeouts(slog.New(slog.DiscardHandler), httpx.DefaultTimeouts,
		httpx.CORS([]string{"https://trusted.example"}, httpx.PrivateByDefault(router)))

	cases := []struct {
		path, origin string
		vary         string
		allowed      bool
	}{
		{"/api/v1/public", "", "Origin", false},
		{"/api/v1/public", "https://trusted.example", "Origin", true},
		{"/api/v1/public", "https://evil.example", "Origin", false},
		{"/api/v1/private", "", "Origin,Cookie", false},
		{"/api/v1/private", "https://trusted.example", "Origin,Cookie", true},
		{"/api/v1/missing", "", "Origin,Cookie", false},
		{"/app/page", "", "Origin", false},
		{"/app/page", "https://trusted.example", "Origin", true},
	}
	for _, tc := range cases {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest("GET", tc.path, nil)
		if tc.origin != "" {
			req.Header.Set("Origin", tc.origin)
		}
		handler.ServeHTTP(rec, req)
		h := rec.Header()
		if got := strings.Join(h.Values("Vary"), ","); got != tc.vary {
			t.Errorf("%s origin %q: Vary %q, want %q", tc.path, tc.origin, got, tc.vary)
		}
		allowOrigin, allowCreds := h.Get("Access-Control-Allow-Origin"), h.Get("Access-Control-Allow-Credentials")
		if tc.allowed != (allowOrigin == tc.origin && allowCreds == "true") || !tc.allowed && (allowOrigin != "" || allowCreds != "") {
			t.Errorf("%s origin %q: Allow-Origin %q, Allow-Credentials %q", tc.path, tc.origin, allowOrigin, allowCreds)
		}
	}

	// Two requests must not share header state through the shared values.
	first := httptest.NewRecorder()
	handler.ServeHTTP(first, httptest.NewRequest("GET", "/api/v1/private", nil))
	first.Header().Add("Vary", "Accept-Encoding")
	second := httptest.NewRecorder()
	handler.ServeHTTP(second, httptest.NewRequest("GET", "/api/v1/private", nil))
	if got := strings.Join(second.Header().Values("Vary"), ","); got != "Origin,Cookie" {
		t.Errorf("Vary leaked between responses: %q", got)
	}
}
