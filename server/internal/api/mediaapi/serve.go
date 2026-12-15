package mediaapi

import (
	"cmp"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/zekurio/alloy/server/internal/httpx"
	"github.com/zekurio/alloy/server/internal/storage"
)

// Response headers are assigned as single-element slices directly, which
// skips the canonicalisation and allocation of Header.Set on this hot path.
var (
	acceptRangesBytes = []string{"bytes"}
	immutableCache    = []string{"public, max-age=31536000, immutable"}
)

func headerValue(v string) []string { return []string{v} }

// rangedFile is one clip file served with Range and conditional support.
type rangedFile struct {
	store        *storage.Store
	key          string
	contentType  string
	etag         string
	cacheControl string
	// unavailable is the 404 message when the bytes are missing.
	unavailable string
}

// A HEAD response uses the same range and cache logic without opening the file.
func openMedia(r *http.Request, store *storage.Store, key string) (*storage.Object, error) {
	if r.Method != http.MethodHead {
		return store.Open(key)
	}
	info, err := store.Stat(key)
	if err != nil {
		return nil, err
	}
	return &storage.Object{Info: info}, nil
}

func closeMedia(obj *storage.Object) {
	if obj.File != nil {
		obj.File.Close()
	}
}

// serveRanged answers GET or HEAD for a stored clip file, in the order the
// spec gives: If-None-Match (weak, before the file is opened), then a single
// Range honoured only under a matching If-Range, then the body.
func serveRanged(w http.ResponseWriter, r *http.Request, f rangedFile) error {
	if ifNoneMatch(r.Header, f.etag) {
		// Stat, not open: a revalidation needs only the modification time
		// and must still 404 when the bytes are gone.
		info, err := f.store.Stat(f.key)
		if err != nil {
			return missing(r, f.key, f.unavailable, err)
		}
		header := w.Header()
		setMediaHeaders(header, f, httpDate(info.ModTime))
		w.WriteHeader(http.StatusNotModified)
		return nil
	}

	obj, err := openMedia(r, f.store, f.key)
	if err != nil {
		return missing(r, f.key, f.unavailable, err)
	}
	defer closeMedia(obj)

	lastModified := httpDate(obj.ModTime)
	header := w.Header()
	setMediaHeaders(header, f, lastModified)
	size := obj.Size
	rangeHeader := r.Header.Get("Range")
	if rangeHeader != "" && rangeHonoured(r.Header.Get("If-Range"), f.etag, lastModified) {
		start, end, kind := parseRange(rangeHeader, size)
		switch kind {
		case rangeUnsatisfiable:
			header["Content-Range"] = headerValue("bytes */" + strconv.FormatInt(size, 10))
			return httpx.NewError(http.StatusRequestedRangeNotSatisfiable, "range_not_satisfiable", "Range not satisfiable")
		case rangeSatisfiable:
			length := end - start + 1
			header["Content-Type"] = headerValue(cmp.Or(f.contentType, obj.ContentType))
			header["Content-Range"] = headerValue("bytes " + strconv.FormatInt(start, 10) + "-" +
				strconv.FormatInt(end, 10) + "/" + strconv.FormatInt(size, 10))
			header["Content-Length"] = headerValue(strconv.FormatInt(length, 10))
			w.WriteHeader(http.StatusPartialContent)
			if r.Method == http.MethodHead {
				return nil
			}
			if start > 0 {
				if _, err := obj.File.Seek(start, io.SeekStart); err != nil {
					return nil // headers are out; nothing useful to send
				}
			}
			httpx.Copy(w, r, obj.File, length) //nolint:errcheck // see sendWhole
			return nil
		}
	}

	sendWhole(w, r, obj, f.contentType)
	return nil
}

func setMediaHeaders(header http.Header, f rangedFile, lastModified string) {
	header["Accept-Ranges"] = acceptRangesBytes
	header["Cache-Control"] = headerValue(f.cacheControl)
	header["Etag"] = headerValue(f.etag)
	header["Last-Modified"] = headerValue(lastModified)
}

// Copy reaches sendfile with rolling write deadlines. By the time a client
// stalls or disconnects the headers are out, so only the deferred close remains.
func sendWhole(w http.ResponseWriter, r *http.Request, obj *storage.Object, contentType string) {
	h := w.Header()
	h["Content-Type"] = headerValue(cmp.Or(contentType, obj.ContentType))
	h["Content-Length"] = headerValue(strconv.FormatInt(obj.Size, 10))
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		httpx.Copy(w, r, obj.File, obj.Size) //nolint:errcheck
	}
}

func missingObject(err error) bool {
	return errors.Is(err, storage.ErrNotFound) || errors.Is(err, storage.ErrKeyEscapesRoot)
}

// missing turns a failed Stat/Open into the response. Bytes that the row
// promises but storage lacks are a 404 logged as an error; any other
// failure is a 500.
func missing(r *http.Request, key, message string, err error) error {
	if missingObject(err) {
		httpx.Logger(r.Context()).Error("bytes missing under "+key, "scope", "media")
		return httpx.NotFound(message)
	}
	return err
}

func httpDate(t time.Time) string { return t.UTC().Format(http.TimeFormat) }

// ifNoneMatch is the RFC 9110 §13.1.2 check with weak comparison: a
// comma-separated list, "*" matching anything, W/ prefixes ignored.
func ifNoneMatch(header http.Header, etag string) bool {
	values := header["If-None-Match"]
	if len(values) == 0 {
		return false
	}
	return etagListMatches(values[0], etag)
}

func etagListMatches(list, etag string) bool {
	list = strings.TrimSpace(list)
	if list == "" {
		return false
	}
	current := weakValue(etag)
	for candidate := range strings.SplitSeq(list, ",") {
		token := strings.TrimSpace(candidate)
		if token == "*" || weakValue(token) == current {
			return true
		}
	}
	return false
}

func weakValue(tag string) string {
	tag = strings.TrimSpace(tag)
	if rest, ok := strings.CutPrefix(tag, "W/"); ok {
		return strings.TrimSpace(rest)
	}
	return tag
}

// rangeHonoured applies If-Range: without one the range stands; with one it
// stands only when the trimmed validator is exactly the current ETag or
// Last-Modified string. A stale validator means the client's partial copy
// came from other bytes, so it gets the whole file.
func rangeHonoured(ifRange, etag, lastModified string) bool {
	if ifRange == "" {
		return true
	}
	validator := strings.TrimSpace(ifRange)
	return validator == etag || validator == lastModified
}

type rangeKind uint8

const (
	rangeNone rangeKind = iota
	rangeUnsatisfiable
	rangeSatisfiable
)

// parseRange reads `bytes=A-B`, `bytes=A-` or `bytes=-N` (trimmed, matched
// exactly) into inclusive offsets. Any other form is ignored. Numbers too
// large for int64 saturate: a huge start is unsatisfiable, a huge end
// clamps, a huge suffix is the whole file.
func parseRange(header string, size int64) (start, end int64, kind rangeKind) {
	spec, ok := strings.CutPrefix(strings.TrimSpace(header), "bytes=")
	if !ok {
		return 0, 0, rangeNone
	}
	startText, endText, ok := strings.Cut(spec, "-")
	if !ok || (startText == "" && endText == "") || !allDigits(startText) || !allDigits(endText) {
		return 0, 0, rangeNone
	}
	end = size - 1
	if startText == "" {
		start = max(0, size-saturatingParse(endText))
	} else {
		start = saturatingParse(startText)
		if endText != "" {
			end = min(end, saturatingParse(endText))
		}
	}
	if start >= size || start > end {
		return 0, 0, rangeUnsatisfiable
	}
	return start, end, rangeSatisfiable
}

func allDigits(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// The input contains only digits. On overflow ParseInt returns MaxInt64.
func saturatingParse(digits string) int64 {
	n, _ := strconv.ParseInt(digits, 10, 64)
	return n
}
