package mediaapi

import (
	"encoding/base64"
	"net/http"
	"strconv"

	"github.com/zekurio/alloy/server/internal/httpx"
	"github.com/zekurio/alloy/server/internal/storage"
)

var (
	userAssetRoles = []string{"avatar", "banner"}
	gameAssetRoles = []string{"hero", "grid", "logo", "icon"}
)

func (a *API) getUserAsset(w http.ResponseWriter, r *http.Request) error {
	return a.serveImmutableAsset(w, r, userAssetRoles)
}

func (a *API) getGameAsset(w http.ResponseWriter, r *http.Request) error {
	return a.serveImmutableAsset(w, r, gameAssetRoles)
}

// serveImmutableAsset serves an uploaded avatar, banner or game artwork.
// Every upload writes a new key, so the bytes behind a key never change: no
// database lookup, only the key's shape and the file. The ETag covers size
// and mtime as well as the key.
func (a *API) serveImmutableAsset(w http.ResponseWriter, r *http.Request, roles []string) error {
	key := r.PathValue("key")
	if !validAssetKey(key, roles) {
		return httpx.NotFound()
	}

	if _, conditional := r.Header["If-None-Match"]; conditional {
		info, err := a.assetFiles.Stat(key)
		if err != nil {
			return assetMissing(err)
		}
		etag := assetETag(key, info)
		if ifNoneMatch(r.Header, etag) {
			setAssetHeaders(w.Header(), etag, info)
			w.WriteHeader(http.StatusNotModified)
			return nil
		}
	}

	obj, err := openMedia(r, a.assetFiles, key)
	if err != nil {
		return assetMissing(err)
	}
	defer closeMedia(obj)
	header := w.Header()
	setAssetHeaders(header, assetETag(key, obj.Info), obj.Info)
	header["Content-Type"] = headerValue(obj.ContentType)
	header["Content-Length"] = headerValue(strconv.FormatInt(obj.Size, 10))
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		sendBody(w, r, obj)
	}
	return nil
}

func setAssetHeaders(header http.Header, etag string, info storage.Info) {
	header["Etag"] = headerValue(etag)
	header["Last-Modified"] = headerValue(httpDate(info.ModTime))
	header["Cache-Control"] = immutableCache
}

func assetMissing(err error) error {
	if err == storage.ErrNotFound || err == storage.ErrKeyEscapesRoot {
		return httpx.NotFound()
	}
	return err
}

// assetETag is `"<base64url of '<key>:<size>:<mtime ms>'>"`, without
// padding.
func assetETag(key string, info storage.Info) string {
	raw := key + ":" + strconv.FormatInt(info.Size, 10) + ":" + strconv.FormatInt(info.ModTime.UnixMilli(), 10)
	return `"` + base64.RawURLEncoding.EncodeToString([]byte(raw)) + `"`
}

// validAssetKey matches, case-insensitively,
// ^[0-9a-f]{2}/[0-9a-f]{2}/<uuid>/(role)-[0-9a-f]{32}\.webp$ without a
// regular expression, since every image request runs it.
func validAssetKey(key string, roles []string) bool {
	// aa/bb/ + 36-char uuid + /
	const dirLen = 2 + 1 + 2 + 1 + 36 + 1
	if len(key) < dirLen+1+32+5 {
		return false
	}
	if !hexRun(key[0:2]) || key[2] != '/' || !hexRun(key[3:5]) || key[5] != '/' ||
		!uuidShape(key[6:42]) || key[42] != '/' {
		return false
	}
	file := key[dirLen:]
	const tail = 1 + 32 + 5 // -<32 hex>.webp
	if len(file) <= tail {
		return false
	}
	role, rest := file[:len(file)-tail], file[len(file)-tail:]
	if rest[0] != '-' || !hexRun(rest[1:33]) || !equalFoldASCII(rest[33:], ".webp") {
		return false
	}
	for _, candidate := range roles {
		if equalFoldASCII(role, candidate) {
			return true
		}
	}
	return false
}

func hexRun(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') && (c < 'A' || c > 'F') {
			return false
		}
	}
	return true
}

func uuidShape(s string) bool {
	for i := 0; i < len(s); i++ {
		switch i {
		case 8, 13, 18, 23:
			if s[i] != '-' {
				return false
			}
		default:
			if !hexRun(s[i : i+1]) {
				return false
			}
		}
	}
	return true
}

func equalFoldASCII(s, lower string) bool {
	if len(s) != len(lower) {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if 'A' <= c && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c != lower[i] {
			return false
		}
	}
	return true
}
