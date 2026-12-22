package web

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/elster-works/funkbild/server/internal/httpx"
)

// Every file under /assets/ carries a content hash in its name, so it is
// cached forever; deploys reference new names through index.html, which
// stays no-cache.
const assetCacheControl = "public, max-age=31536000, immutable"

// The fixed files in the build root have no hash, so they get a day, then
// revalidate against an ETag computed at startup.
const staticCacheControl = "public, max-age=86400"

// staticFiles maps request paths to files in the build root. Nothing else in
// the root is served directly; other paths get the app shell.
var staticFiles = [...]struct{ route, file string }{
	{"/logo.png", "logo.png"},
	{"/logo.svg", "logo.svg"},
	// Square on purpose: iOS rounds touch icons itself and fills transparent
	// corners with black.
	{"/apple-touch-icon.png", "apple-touch-icon.png"},
	{"/favicon.ico", "logo.png"},
	{"/robots.txt", "robots.txt"},
}

// file is one servable file from the startup index. Header values are
// preallocated one-element slices with len == cap, assigned straight into the
// response header map: a later Add copies instead of writing into the shared
// array.
type file struct {
	cacheControl []string
	contentType  []string
	// precompressible files always vary on Accept-Encoding.
	precompressible bool
	identity        variant
	br, gzip        *variant
}

type variant struct {
	path          string
	contentLength []string
	encoding      []string // nil for identity
	// etag is the strong validator of this variant's bytes, set only on
	// fixed static files: hashed /assets/ names never need revalidation.
	etag []string
}

func headerValue(v string) []string { return []string{v} }

// Keep the compression flags in sync with the precompress plugin in web/vite.config.ts.
var assetTypes = map[string]struct {
	contentType     string
	precompressible bool
}{
	".html":        {"text/html; charset=utf-8", false},
	".css":         {"text/css; charset=utf-8", true},
	".js":          {"text/javascript; charset=utf-8", true},
	".mjs":         {"text/javascript; charset=utf-8", false},
	".json":        {"application/json; charset=utf-8", true},
	".png":         {"image/png", false},
	".jpg":         {"image/jpeg", false},
	".jpeg":        {"image/jpeg", false},
	".svg":         {"image/svg+xml", true},
	".webp":        {"image/webp", false},
	".ico":         {"image/x-icon", false},
	".txt":         {"text/plain; charset=utf-8", true},
	".woff2":       {"font/woff2", false},
	".woff":        {"font/woff", false},
	".webmanifest": {"application/octet-stream", true},
}

func newFile(path, cacheControl string, lookup func(string) (int64, bool)) *file {
	size, ok := lookup(path)
	if !ok {
		return nil
	}
	kind := assetTypes[filepath.Ext(path)]
	if kind.contentType == "" {
		kind.contentType = "application/octet-stream"
	}
	f := &file{
		cacheControl:    headerValue(cacheControl),
		contentType:     headerValue(kind.contentType),
		precompressible: kind.precompressible,
		identity:        variant{path: path, contentLength: headerValue(strconv.FormatInt(size, 10))},
	}
	if kind.precompressible {
		compressed := func(path, encoding string) *variant {
			size, ok := lookup(path)
			if !ok {
				return nil
			}
			return &variant{path: path, contentLength: headerValue(strconv.FormatInt(size, 10)), encoding: headerValue(encoding)}
		}
		f.br = compressed(path+".br", "br")
		f.gzip = compressed(path+".gz", "gzip")
	}
	return f
}

// indexFiles maps request paths to the build's assets and fixed root files.
// Requests never contribute to a filesystem path.
//
// A .br or .gz file next to a precompressible file is only a variant of it and
// is not served directly; a request for it gets the 404. Symlinks to regular
// files are followed, symlinked directories are not.
func indexFiles(dist string) (map[string]*file, error) {
	root := filepath.Join(dist, "assets")
	sizes := map[string]int64{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if path == root && errors.Is(err, fs.ErrNotExist) {
				return fs.SkipAll
			}
			return err
		}
		if d.IsDir() {
			return nil
		}
		info, err := os.Stat(path)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return nil // dangling symlink
			}
			return err
		}
		if info.Mode().IsRegular() {
			sizes[path] = info.Size()
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("index web assets: %w", err)
	}

	lookup := func(path string) (int64, bool) {
		size, ok := sizes[path]
		return size, ok
	}
	files := make(map[string]*file, len(sizes)+len(staticFiles))
	for path := range sizes {
		if ext := filepath.Ext(path); ext == ".br" || ext == ".gz" {
			base := strings.TrimSuffix(path, ext)
			if _, ok := sizes[base]; ok && assetTypes[filepath.Ext(base)].precompressible {
				continue
			}
		}
		rel, err := filepath.Rel(dist, path)
		if err != nil {
			return nil, fmt.Errorf("index web assets: %w", err)
		}
		files["/"+filepath.ToSlash(rel)] = newFile(path, assetCacheControl, lookup)
	}

	// Reserve missing root files too, so they get a 404 instead of the app shell.
	stat := func(path string) (int64, bool) {
		info, err := os.Stat(path)
		if err != nil || !info.Mode().IsRegular() {
			return 0, false
		}
		return info.Size(), true
	}
	for _, s := range staticFiles {
		f := newFile(filepath.Join(dist, s.file), staticCacheControl, stat)
		if err := setETags(f); err != nil {
			return nil, err
		}
		files[s.route] = f
	}
	return files, nil
}

// setETags gives every stored variant of f a strong ETag from its bytes,
// read once here so a revalidation or HEAD never opens the file.
func setETags(f *file) error {
	if f == nil {
		return nil
	}
	for _, v := range []*variant{&f.identity, f.br, f.gzip} {
		if v == nil {
			continue
		}
		etag, err := fileETag(v.path)
		if err != nil {
			return fmt.Errorf("index web assets: %w", err)
		}
		v.etag = headerValue(etag)
	}
	return nil
}

// fileETag is the first 16 hex digits of the SHA-256 of a file, quoted.
func fileETag(path string) (string, error) {
	in, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer in.Close()
	sum := sha256.New()
	if _, err := io.Copy(sum, in); err != nil {
		return "", err
	}
	return `"` + hex.EncodeToString(sum.Sum(nil)[:8]) + `"`, nil
}

// acceptedEncodings reports whether Accept-Encoding accepts br and gzip.
// Entries are split at ';', the coding compared case-insensitively, and an
// entry whose first q parameter is zero is refused. Any other q accepts;
// q-values do not rank, and '*' is not expanded.
func acceptedEncodings(header string) (br, gzip bool) {
	for header != "" && !(br && gzip) {
		var entry string
		entry, header, _ = strings.Cut(header, ",")
		coding, params, _ := strings.Cut(strings.TrimSpace(entry), ";")
		switch {
		case strings.EqualFold(coding, "br"):
			br = br || !refusedByQuality(params)
		case strings.EqualFold(coding, "gzip"):
			gzip = gzip || !refusedByQuality(params)
		}
	}
	return br, gzip
}

func refusedByQuality(params string) bool {
	for params != "" {
		var param string
		param, params, _ = strings.Cut(params, ";")
		param = strings.TrimSpace(param)
		if len(param) < 2 || (param[0] != 'q' && param[0] != 'Q') || param[1] != '=' {
			continue
		}
		// Number(""), like Number("0.0"), is zero in JavaScript.
		value := strings.TrimSpace(param[2:])
		if value == "" {
			return true
		}
		q, err := strconv.ParseFloat(value, 64)
		return err == nil && q == 0
	}
	return false
}

// serveFile answers a GET or HEAD for an indexed file. Fixed static files
// carry their startup ETag and answer a matching If-None-Match with 304;
// hashed assets get no validator. There is no Last-Modified or Range
// handling: http.ServeContent would add them.
func serveFile(w http.ResponseWriter, r *http.Request, f *file) error {
	v := &f.identity
	if f.br != nil || f.gzip != nil {
		br, gzip := acceptedEncodings(r.Header.Get("Accept-Encoding"))
		switch {
		case br && f.br != nil:
			v = f.br
		case gzip && f.gzip != nil:
			v = f.gzip
		}
	}

	if v.etag != nil && httpx.IfNoneMatch(r, v.etag[0]) {
		setCacheHeaders(w.Header(), f, v)
		w.WriteHeader(http.StatusNotModified)
		return nil
	}

	var body *os.File
	if r.Method != http.MethodHead {
		var err error
		body, err = os.Open(v.path)
		if err != nil {
			// Removed since startup: the same 404 as a file never indexed.
			if errors.Is(err, fs.ErrNotExist) {
				writeNotFound(w)
				return nil
			}
			return fmt.Errorf("open web asset: %w", err)
		}
		defer body.Close()
	}

	header := w.Header()
	setCacheHeaders(header, f, v)
	header["Content-Type"] = f.contentType
	header["Content-Length"] = v.contentLength
	if v.encoding != nil {
		header["Content-Encoding"] = v.encoding
	}
	w.WriteHeader(http.StatusOK)
	if body == nil {
		return nil
	}
	// The rolling write deadline cuts off a client that stops reading; the
	// copy still reaches sendfile.
	httpx.Copy(w, r, body, -1) //nolint:errcheck // the client went away; nothing to report
	return nil
}

// setCacheHeaders sets the headers a 200 and a 304 share.
func setCacheHeaders(header http.Header, f *file, v *variant) {
	if f.precompressible {
		// Caches must key on Accept-Encoding even when this client gets the
		// identity file, since the next one may get a variant.
		header.Add("Vary", "Accept-Encoding")
	}
	header["Cache-Control"] = f.cacheControl
	if v.etag != nil {
		header["Etag"] = v.etag
	}
}
