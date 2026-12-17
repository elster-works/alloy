package httpx

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

func gzipRequest() *http.Request {
	r := httptest.NewRequest("GET", "/", nil)
	r.Header.Set("Accept-Encoding", "gzip")
	return r
}

func gunzip(t *testing.T, body []byte) string {
	t.Helper()
	zr, err := gzip.NewReader(bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	out, err := io.ReadAll(zr)
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

// At most GOMAXPROCS responses compress at once: with every slot taken, a
// response waits for one instead of building another 1.2 MiB writer.
func TestGzipWritersBounded(t *testing.T) {
	if cap(gzipWriters) != max(1, runtime.GOMAXPROCS(0)) {
		t.Fatalf("%d slots, GOMAXPROCS %d", cap(gzipWriters), runtime.GOMAXPROCS(0))
	}
	held := make([]*gzip.Writer, 0, cap(gzipWriters))
	for range cap(gzipWriters) {
		held = append(held, <-gzipWriters)
	}
	body := []byte(strings.Repeat("compressible ", 1000))
	rec := httptest.NewRecorder()
	done := make(chan struct{})
	go func() {
		WriteCompressed(rec, gzipRequest(), http.StatusOK, headerValue("text/plain"), body)
		close(done)
	}()
	select {
	case <-done:
		t.Fatal("compressed without a free slot")
	case <-time.After(50 * time.Millisecond):
	}
	gzipWriters <- held[0]
	<-done
	for _, gw := range held[1:] {
		gzipWriters <- gw
	}
	if rec.Header().Get("Content-Encoding") != "gzip" || gunzip(t, rec.Body.Bytes()) != string(body) {
		t.Fatalf("response %q %d bytes", rec.Header().Get("Content-Encoding"), rec.Body.Len())
	}
	if len(gzipWriters) != cap(gzipWriters) {
		t.Fatalf("%d of %d slots still held", cap(gzipWriters)-len(gzipWriters), cap(gzipWriters))
	}
}

// A compression that panics still gives its slot back, without the writer
// it left half used.
func TestGzipSlotSurvivesPanic(t *testing.T) {
	for range cap(gzipWriters) + 1 {
		func() {
			defer func() {
				if recover() == nil {
					t.Fatal("compressing into a nil buffer did not panic")
				}
			}()
			gzipInto(nil, []byte("body")) //nolint:errcheck
		}()
	}
	if len(gzipWriters) != cap(gzipWriters) {
		t.Fatalf("%d of %d slots lost", cap(gzipWriters)-len(gzipWriters), cap(gzipWriters))
	}
	var buf bytes.Buffer
	if err := gzipInto(&buf, []byte("still works")); err != nil || gunzip(t, buf.Bytes()) != "still works" {
		t.Fatalf("after the panics: %v", err)
	}
}

// Many more concurrent responses than slots all complete with intact
// bodies, and every slot is released.
func TestGzipConcurrentResponses(t *testing.T) {
	var wg sync.WaitGroup
	for i := range 4 * cap(gzipWriters) {
		wg.Go(func() {
			body := []byte(strings.Repeat(string(rune('a'+i%26))+" body ", 500))
			rec := httptest.NewRecorder()
			WriteCompressed(rec, gzipRequest(), http.StatusOK, headerValue("text/plain"), body)
			if got := gunzip(t, rec.Body.Bytes()); got != string(body) {
				t.Errorf("response %d differs", i)
			}
		})
	}
	wg.Wait()
	if len(gzipWriters) != cap(gzipWriters) {
		t.Fatalf("%d of %d slots still held", cap(gzipWriters)-len(gzipWriters), cap(gzipWriters))
	}
}

// Writers survive a trim period with traffic in it, are dropped after one
// without, and are rebuilt on demand.
func TestGzipWritersTrimmedWhenIdle(t *testing.T) {
	live := func() int {
		n := 0
		for range cap(gzipWriters) {
			gw := <-gzipWriters
			if gw != nil {
				n++
			}
			gzipWriters <- gw
		}
		return n
	}
	body := []byte(strings.Repeat("compressible ", 1000))
	compress := func() {
		t.Helper()
		rec := httptest.NewRecorder()
		WriteCompressed(rec, gzipRequest(), http.StatusOK, headerValue("text/plain"), body)
		if gunzip(t, rec.Body.Bytes()) != string(body) {
			t.Fatal("compressed body differs")
		}
	}

	compress()
	if !gzipTrimArmed.Load() {
		t.Fatal("no trim armed after use")
	}
	trimGzipWriters() // used during this period: keep the writers
	if live() == 0 {
		t.Fatal("writers dropped while in use")
	}
	trimGzipWriters() // idle for a period: drop them
	if n := live(); n != 0 {
		t.Fatalf("%d writers kept after idling", n)
	}
	if gzipTrimArmed.Load() {
		t.Fatal("trim still armed while idle")
	}
	compress()
	if live() == 0 || !gzipTrimArmed.Load() {
		t.Fatal("no writer rebuilt after a trim")
	}
}

// BenchmarkWriteCompressedParallel compresses a feed-sized JSON body from
// many goroutines; compare B/op and ns/op with and without the slot bound.
func BenchmarkWriteCompressedParallel(b *testing.B) {
	body := bytes.Repeat([]byte(`{"id":"0e19dadd-934b-44e2-b1ce-ce7374c5760e","title":"clip title","views":123},`), 300)
	b.SetParallelism(8)
	b.ReportAllocs()
	b.RunParallel(func(pb *testing.PB) {
		w := &benchWriter{}
		r := gzipRequest()
		for pb.Next() {
			w.header = make(http.Header)
			WriteCompressed(w, r, http.StatusOK, jsonContentType, body)
		}
	})
}
