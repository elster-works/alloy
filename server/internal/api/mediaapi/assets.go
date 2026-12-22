package mediaapi

import (
	"encoding/base64"
	"net/http"
	"strconv"

	"github.com/elster-works/funkbild/server/internal/httpx"
	"github.com/elster-works/funkbild/server/internal/storage"
)

func (a *API) getUserAsset(w http.ResponseWriter, r *http.Request) error {
	return a.serveImmutableAsset(w, r, storage.IsUserAssetKey)
}

func (a *API) getGameAsset(w http.ResponseWriter, r *http.Request) error {
	return a.serveImmutableAsset(w, r, storage.IsGameAssetKey)
}

// serveImmutableAsset serves an uploaded avatar, banner or game artwork.
// Every upload writes a new key, so the bytes behind a key never change: no
// database lookup, only the key's shape and the file. The ETag covers size
// and mtime as well as the key.
func (a *API) serveImmutableAsset(w http.ResponseWriter, r *http.Request, valid func(string) bool) error {
	key := r.PathValue("key")
	if !valid(key) {
		return httpx.NotFound()
	}

	if _, conditional := r.Header["If-None-Match"]; conditional {
		info, err := a.Storage.Assets.Stat(key)
		if err != nil {
			return assetMissing(err)
		}
		etag := assetETag(key, info)
		if httpx.IfNoneMatch(r, etag) {
			setAssetHeaders(w.Header(), etag, info)
			w.WriteHeader(http.StatusNotModified)
			return nil
		}
	}

	obj, err := openMedia(r, a.Storage.Assets, key)
	if err != nil {
		return assetMissing(err)
	}
	defer closeMedia(obj)
	setAssetHeaders(w.Header(), assetETag(key, obj.Info), obj.Info)
	sendWhole(w, r, obj, obj.ContentType)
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
