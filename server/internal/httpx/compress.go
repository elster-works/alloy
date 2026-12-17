package httpx

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
)

const gzipMinBytes = 1024

var (
	gzipEncodingHeader = headerValue("gzip")
	gzipWriterPool     = sync.Pool{
		New: func() any {
			// BestSpeed (level 1) cuts JSON/HTML wire size ~75% at a fraction of default CPU cost.
			w, _ := gzip.NewWriterLevel(io.Discard, gzip.BestSpeed)
			return w
		},
	}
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

func appendVaryAcceptEncoding(header http.Header) {
	for _, existing := range header["Vary"] {
		for token := range strings.SplitSeq(existing, ",") {
			if strings.EqualFold(strings.TrimSpace(token), "Accept-Encoding") {
				return
			}
		}
	}
	header.Add("Vary", "Accept-Encoding")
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
		appendVaryAcceptEncoding(header)
		buf := gzipBufferPool.Get().(*bytes.Buffer)
		buf.Reset()
		gw := gzipWriterPool.Get().(*gzip.Writer)
		gw.Reset(buf)
		_, writeErr := gw.Write(body)
		closeErr := gw.Close()
		gzipWriterPool.Put(gw)
		if writeErr == nil && closeErr == nil && buf.Len() < len(body) {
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

// WriteCompressed writes a buffered response body, gzip-compressing it when r
// accepts gzip and the body is large enough to benefit. Used by the app shell.
func WriteCompressed(w http.ResponseWriter, r *http.Request, status int, contentType []string, body []byte) {
	allowGzip := r.Method != http.MethodHead && AcceptsGzip(r.Header.Get("Accept-Encoding"))
	writeBody(w, status, contentType, body, allowGzip)
}
