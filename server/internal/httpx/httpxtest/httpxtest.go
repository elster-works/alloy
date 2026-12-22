// Package httpxtest helps test how handlers treat clients that stall: a
// server and a client with small socket buffers, so a client that stops
// reading blocks the server's writes after a few KiB instead of megabytes,
// and counters for the goroutines and descriptors a handler leaves behind.
package httpxtest

import (
	"bufio"
	"bytes"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/elster-works/funkbild/server/internal/httpx"
	"github.com/elster-works/funkbild/server/internal/testutil"
)

// SyncBuffer collects log output from concurrent handlers.
type SyncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *SyncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *SyncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// smallBuffer is the socket buffer size asked for; the kernel doubles it
// and enforces a floor, which still leaves tens of KiB in flight at most.
const smallBuffer = 4 << 10

// Serve starts handler on loopback with small send buffers on every
// accepted connection and returns its address.
func Serve(t testing.TB, handler http.Handler) string {
	t.Helper()
	srv := httptest.NewUnstartedServer(handler)
	srv.Listener = smallListener{srv.Listener}
	srv.Start()
	t.Cleanup(srv.Close)
	return srv.Listener.Addr().String()
}

type smallListener struct{ net.Listener }

func (l smallListener) Accept() (net.Conn, error) {
	conn, err := l.Listener.Accept()
	if tcp, ok := conn.(*net.TCPConn); ok {
		tcp.SetWriteBuffer(smallBuffer) //nolint:errcheck // best effort; the test sends enough either way
	}
	return conn, err
}

// Dial opens a raw connection to addr with a small receive buffer, set
// before connecting so the advertised window starts small.
func Dial(t testing.TB, addr string) net.Conn {
	t.Helper()
	dialer := net.Dialer{Control: func(_, _ string, raw syscall.RawConn) error {
		var sockErr error
		err := raw.Control(func(fd uintptr) {
			sockErr = syscall.SetsockoptInt(int(fd), syscall.SOL_SOCKET, syscall.SO_RCVBUF, smallBuffer)
		})
		if err != nil {
			return err
		}
		return sockErr
	}}
	conn, err := dialer.Dial("tcp", addr)
	if err != nil {
		t.Fatalf("dial %s: %v", addr, err)
	}
	t.Cleanup(func() { conn.Close() })
	return conn
}

// Request writes a GET for path with the given extra header lines
// ("Name: value"), checks the response head, then stops reading.
func Request(t testing.TB, conn net.Conn, path string, want int, headers ...string) {
	t.Helper()
	req := "GET " + path + " HTTP/1.1\r\nHost: test\r\n"
	for _, h := range headers {
		req += h + "\r\n"
	}
	if _, err := conn.Write([]byte(req + "\r\n")); err != nil {
		t.Fatalf("write request: %v", err)
	}
	// Byte by byte, so nothing past the head is consumed from the socket.
	conn.SetReadDeadline(time.Now().Add(10 * time.Second)) //nolint:errcheck
	defer conn.SetReadDeadline(time.Time{})                //nolint:errcheck
	r := bufio.NewReaderSize(oneByteReader{conn}, 16)
	status, err := r.ReadString('\n')
	if err != nil {
		t.Fatalf("read status: %v", err)
	}
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			t.Fatalf("read headers: %v", err)
		}
		if line == "\r\n" {
			break
		}
	}
	if expected := fmt.Sprintf("HTTP/1.1 %d %s", want, http.StatusText(want)); strings.TrimSpace(status) != expected {
		t.Fatalf("%s status %q, want %q", path, status, expected)
	}
}

// CheckWriteStall leaves the client socket open after the response head.
// The handler should exit at the write deadline and release its descriptors.
func CheckWriteStall(t testing.TB, addr, frame string, timeout time.Duration, send func(net.Conn)) {
	t.Helper()
	handlers, files := Goroutines(frame), OpenFiles(t)
	conn := Dial(t, addr)
	start := time.Now()
	send(conn)
	testutil.Eventually(t, timeout+5*time.Second, frame+" to return", func() (bool, string) {
		n := Goroutines(frame)
		return n <= handlers, fmt.Sprintf("%d handlers running, %d before", n, handlers)
	})
	if elapsed := time.Since(start); elapsed < timeout {
		t.Errorf("cut off after %s, before the %s deadline", elapsed, timeout)
	}
	testutil.Eventually(t, 5*time.Second, "the files and server socket to close", func() (bool, string) {
		n := OpenFiles(t)
		return n <= files+1, fmt.Sprintf("%d open, %d before", n, files)
	})
}

type oneByteReader struct{ c net.Conn }

func (o oneByteReader) Read(p []byte) (int, error) { return o.c.Read(p[:1]) }

// OpenFiles counts the process's open descriptors.
func OpenFiles(t testing.TB) int {
	t.Helper()
	entries, err := os.ReadDir("/proc/self/fd")
	if err != nil {
		t.Skipf("descriptor accounting reads /proc: %v", err)
	}
	return len(entries)
}

// Goroutines counts stacks containing all the given frame names.
func Goroutines(frames ...string) int {
	buf := make([]byte, 1<<20)
	for {
		n := runtime.Stack(buf, true)
		if n < len(buf) {
			buf = buf[:n]
			break
		}
		buf = make([]byte, 2*len(buf))
	}
	count := 0
stacks:
	for stack := range bytes.SplitSeq(buf, []byte("\n\n")) {
		for _, frame := range frames {
			if !bytes.Contains(stack, []byte(frame)) {
				continue stacks
			}
		}
		count++
	}
	return count
}

// Fast are deadlines short enough for tests to see them fire.
func Fast() httpx.Timeouts {
	return httpx.Timeouts{
		Body:       300 * time.Millisecond,
		BodyStall:  300 * time.Millisecond,
		BodyStep:   1 << 10,
		WriteStall: 300 * time.Millisecond,
		WriteStep:  16 << 10,
		Response:   5 * time.Second,
	}
}
