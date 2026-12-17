package httpx

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const gzipMinBytes = 1024

var (
	gzipEncodingHeader = headerValue("gzip")
	// gzipWriters holds one slot per P, each a gzip writer or nil until
	// needed. Each writer carries about 1.2 MiB of compressor state, and
	// compressing a buffered body is pure CPU, so more than one per P only
	// adds memory. A sync.Pool let 64 concurrent responses build 64 writers
	// and dropped them at every GC, so under load they were rebuilt as
	// garbage. A slot is held only while compressing into memory, never
	// while a client reads. Writers are dropped again once compression has
	// been idle for gzipIdle.
	gzipWriters    = newGzipWriters(max(1, runtime.GOMAXPROCS(0)))
	gzipUsed       atomic.Bool
	gzipTrimArmed  atomic.Bool
	gzipBufferPool = sync.Pool{
		New: func() any { return bytes.NewBuffer(make([]byte, 0, 4096)) },
	}
)

// AcceptsGzip reports whether an Accept-Encoding header allows gzip
// (skipping q=0 rejections). Zero allocations on the common path.
func AcceptsGzip(header string) bool {
	if header == "" {
		return false
	}
	for len(header) > 0 {
		var part string
		part, header, _ = strings.Cut(header, ",")
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		enc, params, hasParams := strings.Cut(part, ";")
		if !strings.EqualFold(strings.TrimSpace(enc), "gzip") {
			continue
		}
		if !hasParams {
			return true
		}
		if !qValueZero(params) {
			return true
		}
	}
	return false
}

func qValueZero(params string) bool {
	for len(params) > 0 {
		var item string
		item, params, _ = strings.Cut(params, ";")
		k, v, ok := strings.Cut(item, "=")
		if !ok || !strings.EqualFold(strings.TrimSpace(k), "q") {
			continue
		}
		v = strings.TrimSpace(v)
		if v == "" {
			return false
		}
		// Match 0, 0., 0.0, 0.00, 0.000
		if v[0] != '0' {
			return false
		}
		for i := 1; i < len(v); i++ {
			if v[i] != '.' && v[i] != '0' {
				return false
			}
		}
		return true
	}
	return false
}

type gzipAcceptor interface {
	AcceptsGzip() bool
}

func responseAcceptsGzip(w http.ResponseWriter) bool {
	for cur := w; cur != nil; {
		if a, ok := cur.(gzipAcceptor); ok {
			return a.AcceptsGzip()
		}
		u, ok := cur.(interface{ Unwrap() http.ResponseWriter })
		if !ok {
			return false
		}
		cur = u.Unwrap()
	}
	return false
}

// writeBody writes body with Content-Type and Content-Length, gzip-compressing
// into a pooled buffer when the body is at least gzipMinBytes, the client
// accepts gzip, and Content-Encoding is unset. Compression happens before
// WriteHeader so Content-Length stays exact and sendfile/ReaderFrom wrappers
// are never needed.
func writeBody(w http.ResponseWriter, status int, contentType []string, body []byte, allowGzip bool) {
	header := w.Header()
	header["Content-Type"] = contentType
	if allowGzip && len(body) >= gzipMinBytes && len(header["Content-Encoding"]) == 0 {
		AddVary(header, "Accept-Encoding")
		buf := gzipBufferPool.Get().(*bytes.Buffer)
		buf.Reset()
		if gzipInto(buf, body) == nil && buf.Len() < len(body) {
			header["Content-Encoding"] = gzipEncodingHeader
			header["Content-Length"] = []string{strconv.Itoa(buf.Len())}
			w.WriteHeader(status)
			w.Write(buf.Bytes()) //nolint:errcheck
			if buf.Cap() <= maxPooledBuffer {
				gzipBufferPool.Put(buf)
			}
			return
		}
		if buf.Cap() <= maxPooledBuffer {
			gzipBufferPool.Put(buf)
		}
	}
	header["Content-Length"] = []string{strconv.Itoa(len(body))}
	w.WriteHeader(status)
	w.Write(body) //nolint:errcheck
}

func newGzipWriters(n int) chan *gzip.Writer {
	slots := make(chan *gzip.Writer, n)
	for range n {
		slots <- nil
	}
	return slots
}

// gzipInto compresses body into buf while holding one of gzipWriters.
func gzipInto(buf *bytes.Buffer, body []byte) error {
	gw := <-gzipWriters
	// The slot goes back whatever happens: one lost to a panic would leave
	// later responses waiting for it. A writer that did not finish is
	// dropped with it, not reused.
	var finished *gzip.Writer
	defer func() {
		gzipWriters <- finished
		gzipUsed.Store(true)
		if gzipTrimArmed.CompareAndSwap(false, true) {
			time.AfterFunc(gzipIdle, trimGzipWriters)
		}
	}()
	if gw == nil {
		// BestSpeed (level 1) cuts JSON/HTML wire size ~75% at a fraction of default CPU cost.
		gw, _ = gzip.NewWriterLevel(buf, gzip.BestSpeed)
	} else {
		gw.Reset(buf)
	}
	_, err := gw.Write(body)
	if closeErr := gw.Close(); err == nil {
		err = closeErr
	}
	// Do not pin buf, which may outgrow the buffer pool.
	gw.Reset(io.Discard)
	finished = gw
	return err
}

const gzipIdle = time.Minute

// trimGzipWriters drops the idle writers once no response was compressed
// for a whole gzipIdle, and checks again later otherwise. No timer runs
// while the server compresses nothing.
func trimGzipWriters() {
	if gzipUsed.Swap(false) {
		time.AfterFunc(gzipIdle, trimGzipWriters)
		return
	}
	for range cap(gzipWriters) {
		select {
		case <-gzipWriters:
			gzipWriters <- nil
		default:
		}
	}
	gzipTrimArmed.Store(false)
	// A response compressed while the writers were being dropped saw the
	// timer armed and started none. Start it for that response.
	if gzipUsed.Load() && gzipTrimArmed.CompareAndSwap(false, true) {
		time.AfterFunc(gzipIdle, trimGzipWriters)
	}
}

// WriteCompressed writes a buffered response body, gzip-compressing it when r
// accepts gzip and the body is large enough to benefit. Used by the app shell.
func WriteCompressed(w http.ResponseWriter, r *http.Request, status int, contentType []string, body []byte) {
	allowGzip := r.Method != http.MethodHead && AcceptsGzip(r.Header.Get("Accept-Encoding"))
	writeBody(w, status, contentType, body, allowGzip)
}
