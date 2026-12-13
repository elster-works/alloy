package mediaapi

import (
	"errors"
	"net/http"
	"strconv"
	"unicode/utf8"

	"github.com/zekurio/alloy/server/internal/clips"
	"github.com/zekurio/alloy/server/internal/httpx"
	"github.com/zekurio/alloy/server/internal/media"
	"github.com/zekurio/alloy/server/internal/storage"
)

var privateMediaCache = clips.MediaCacheControl(clips.PrivacyPrivate)

// access validates the clip id and applies policy for the request's viewer,
// in one query.
func (a *API) access(r *http.Request, policy clips.Policy) (*clips.Media, error) {
	id, err := httpx.PathUUID(r, "clipId")
	if err != nil {
		return nil, err
	}
	viewer, err := a.viewer(r)
	if err != nil {
		return nil, err
	}
	return a.clips.Access(r.Context(), id, viewer, policy)
}

// getClipSource serves the default playback tier: the trim cut when there is
// one, else the stored source, so trimmed-away footage never serves from a
// public URL.
func (a *API) getClipSource(w http.ResponseWriter, r *http.Request) error {
	m, err := a.access(r, clips.PolicyStream)
	if err != nil {
		return err
	}
	asset, ok := m.Playback()
	if !ok {
		return httpx.NotFound("Source unavailable")
	}
	return serveRanged(w, r, rangedFile{
		store: a.clipFiles, key: asset.Key, contentType: asset.ContentType,
		etag: asset.ETag("src"), cacheControl: m.CacheControl(), unavailable: "Source unavailable",
	})
}

// getClipOriginal serves the uncut source to the owner's trim editor, so a
// re-trim can widen a previous cut.
func (a *API) getClipOriginal(w http.ResponseWriter, r *http.Request) error {
	m, err := a.access(r, clips.PolicyOwnerAsset)
	if err != nil {
		return err
	}
	if !m.CanManage() {
		return httpx.NotFound()
	}
	asset, ok := m.Original()
	if !ok {
		return httpx.NotFound("Source unavailable")
	}
	return serveRanged(w, r, rangedFile{
		store: a.clipFiles, key: asset.Key, contentType: asset.ContentType,
		etag: asset.ETag("orig"), cacheControl: privateMediaCache, unavailable: "Source unavailable",
	})
}

// getClipWaveform serves the compact uncut audio for the trim editor. It
// stays private even when the clip is public.
func (a *API) getClipWaveform(w http.ResponseWriter, r *http.Request) error {
	m, err := a.access(r, clips.PolicyOwnerAsset)
	if err != nil {
		return err
	}
	if !m.CanManage() {
		return httpx.NotFound()
	}
	asset, ok := m.Waveform()
	if !ok {
		return httpx.NotFound("Waveform unavailable")
	}
	return serveRanged(w, r, rangedFile{
		store: a.clipFiles, key: asset.Key, contentType: asset.ContentType,
		etag: asset.ETag("wfm"), cacheControl: privateMediaCache, unavailable: "Waveform unavailable",
	})
}

// getClipRendition serves one encoded tier. The clip and the rendition come
// from one query.
func (a *API) getClipRendition(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.PathUUID(r, "clipId")
	if err != nil {
		return err
	}
	name := r.PathValue("name")
	if n := utf8.RuneCountInString(name); n < 1 || n > 64 {
		return httpx.ValidationFailed("path parameters", httpx.Issue{Path: "name", Message: "Must be between 1 and 64 characters"})
	}
	viewer, err := a.viewer(r)
	if err != nil {
		return err
	}
	m, rendition, err := a.clips.AccessRendition(r.Context(), id, name, viewer, clips.PolicyStream)
	if err != nil {
		return err
	}
	asset := rendition.Asset()
	return serveRanged(w, r, rangedFile{
		store: a.clipFiles, key: asset.Key, contentType: asset.ContentType,
		etag: asset.ETag("rnd"), cacheControl: m.CacheControl(), unavailable: "Rendition unavailable",
	})
}

var thumbnailWidths = func() []string {
	out := make([]string, len(media.ThumbnailWidths))
	for i, width := range media.ThumbnailWidths {
		out[i] = strconv.Itoa(width)
	}
	return out
}()

// getClipThumbnail serves the full poster JPEG, or with ?w= its WebP copy
// that wide. There is no Range support and no Last-Modified.
func (a *API) getClipThumbnail(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.PathUUID(r, "clipId")
	if err != nil {
		return err
	}
	width := 0
	if values := r.URL.Query()["w"]; len(values) > 0 && values[0] != "" {
		q := httpx.NewQuery(r)
		width, _ = media.ParseThumbnailWidth(q.Enum("w", "", thumbnailWidths...))
		if err := q.Err(); err != nil {
			return err
		}
	}
	viewer, err := a.viewer(r)
	if err != nil {
		return err
	}
	m, err := a.clips.Access(r.Context(), id, viewer, clips.PolicyOwnerAsset)
	if err != nil {
		return err
	}
	if m.ThumbKey == nil {
		return httpx.NotFound("No thumbnail")
	}
	key := *m.ThumbKey

	header := w.Header()
	header["Cache-Control"] = headerValue(m.ThumbnailCacheControl())

	// A variant never changes for its thumbnail, so a cached copy needs no
	// filesystem lookup. The JPEG stands in for a variant that was never
	// written, under its own validator, so the variant replaces it once made.
	var obj *storage.Object
	servedKey := key
	if width != 0 {
		variantKey := media.ThumbnailVariantKey(key, width)
		if etag := clips.ThumbnailETag(variantKey); ifNoneMatch(r.Header, etag) {
			header["Etag"] = headerValue(etag)
			w.WriteHeader(http.StatusNotModified)
			return nil
		}
		obj, err = openMedia(r, a.thumbFiles, variantKey)
		switch {
		case err == nil:
			servedKey = variantKey
			defer closeMedia(obj)
		case errors.Is(err, storage.ErrNotFound) || errors.Is(err, storage.ErrKeyEscapesRoot):
			obj = nil
		default:
			return err
		}
	}
	etag := clips.ThumbnailETag(servedKey)
	header["Etag"] = headerValue(etag)
	if ifNoneMatch(r.Header, etag) {
		w.WriteHeader(http.StatusNotModified)
		return nil
	}
	if obj == nil {
		obj, err = openMedia(r, a.thumbFiles, key)
		if errors.Is(err, storage.ErrNotFound) || errors.Is(err, storage.ErrKeyEscapesRoot) {
			return httpx.NotFound("No thumbnail")
		}
		if err != nil {
			return err
		}
		defer closeMedia(obj)
	}
	header["Content-Type"] = headerValue(obj.ContentType)
	header["Content-Length"] = headerValue(strconv.FormatInt(obj.Size, 10))
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		sendBody(w, r, obj)
	}
	return nil
}

// downloadClip sends the published bytes as an attachment. If-None-Match is
// not evaluated and there is no Range support: a download is always whole.
func (a *API) downloadClip(w http.ResponseWriter, r *http.Request) error {
	m, err := a.access(r, clips.PolicyOwnerAsset)
	if err != nil {
		return err
	}
	asset, ok := m.Playback()
	if !ok {
		return httpx.NotFound("Unknown download")
	}
	obj, err := openMedia(r, a.clipFiles, asset.Key)
	if errors.Is(err, storage.ErrNotFound) || errors.Is(err, storage.ErrKeyEscapesRoot) {
		return httpx.NotFound("Download unavailable")
	}
	if err != nil {
		return err
	}
	defer closeMedia(obj)

	contentType := asset.ContentType
	if contentType == "" {
		contentType = obj.ContentType
	}
	header := w.Header()
	header["Content-Type"] = headerValue(contentType)
	header["Content-Length"] = headerValue(strconv.FormatInt(obj.Size, 10))
	header["Content-Disposition"] = headerValue(clips.ContentDisposition(m.DownloadFilename()))
	header["Cache-Control"] = headerValue(m.CacheControl())
	// The playback URL's version, so a client can tell whether its download
	// still matches the published media.
	header["Etag"] = headerValue(asset.ETag("src"))
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		sendBody(w, r, obj)
	}
	return nil
}
