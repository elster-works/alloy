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
	gzipEncodingHeader = headerValue(string(Gzip))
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

// Encoding is a content coding the server can send. Its value is the token in
// Accept-Encoding and Content-Encoding.
type Encoding string

const (
	Identity Encoding = "identity"
	Gzip     Encoding = "gzip"
	Brotli   Encoding = "br"
)

// NegotiateEncoding picks the content coding of a response from the request's
// Accept-Encoding fields: the one the client weights highest among available,
// which lists the codings the response exists in besides identity, in the
// server's order of preference. That order breaks ties.
//
// A client that names no weight for identity gets it only when nothing else is
// acceptable. One that refuses it still does, rather than an error.
func NegotiateEncoding(accept []string, available ...Encoding) Encoding {
	if len(accept) == 0 || len(available) == 0 {
		return Identity
	}
	const maxTracked = 4
	var named [maxTracked]float64
	var listed [maxTracked]bool
	var identityWeight, wildcard float64
	var identityListed bool
	for _, field := range accept {
		for field != "" {
			var entry string
			entry, field, _ = strings.Cut(field, ",")
			token, params, _ := strings.Cut(entry, ";")
			token = strings.TrimSpace(token)
			switch {
			case token == "":
			case token == "*":
				wildcard = max(wildcard, weightParam(params))
			case strings.EqualFold(token, string(Identity)):
				identityWeight, identityListed = max(identityWeight, weightParam(params)), true
			default:
				for i, coding := range available {
					if i < maxTracked && strings.EqualFold(token, string(coding)) {
						named[i], listed[i] = max(named[i], weightParam(params)), true
					}
				}
			}
		}
	}
	best := Identity
	bestWeight := wildcard
	if identityListed {
		bestWeight = identityWeight
	}
	for i, coding := range available {
		weight := wildcard
		if i < maxTracked && listed[i] {
			weight = named[i]
		}
		if weight > bestWeight || weight == bestWeight && weight > 0 && best == Identity {
			best, bestWeight = coding, weight
		}
	}
	return best
}

// weightParam reads the q parameter, which defaults to 1. An unreadable weight
// is 0: no client fails on a response without a coding.
func weightParam(params string) float64 {
	for params != "" {
		var param string
		param, params, _ = strings.Cut(params, ";")
		name, value, _ := strings.Cut(param, "=")
		if !strings.EqualFold(strings.TrimSpace(name), "q") {
			continue
		}
		weight, err := strconv.ParseFloat(strings.TrimSpace(value), 64)
		if err != nil || !(weight >= 0 && weight <= 1) {
			return 0
		}
		return weight
	}
	return 1
}

// requestAcceptsGzip decides whether a response built in memory is compressed.
func requestAcceptsGzip(r *http.Request) bool {
	return r.Method != http.MethodHead && NegotiateEncoding(r.Header["Accept-Encoding"], Gzip) == Gzip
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
func writeBody(w http.ResponseWriter, status int, contentType []string, body []byte, allowGzip func() bool) {
	header := w.Header()
	header["Content-Type"] = contentType
	if len(body) >= gzipMinBytes && len(header["Content-Encoding"]) == 0 && allowGzip() {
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
	writeBody(w, status, contentType, body, func() bool { return requestAcceptsGzip(r) })
}
