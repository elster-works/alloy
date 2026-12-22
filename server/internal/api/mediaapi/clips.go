package mediaapi

import (
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/elster-works/funkbild/server/internal/clips"
	"github.com/elster-works/funkbild/server/internal/httpx"
	"github.com/elster-works/funkbild/server/internal/media"
)

const privateMediaCache = clips.CacheRevalidatePrivate

// requestVersion returns the first raw v query value without parsing the
// whole query. Version tokens are hex, so an escaped value never matches and
// only costs the fresh cache lifetime.
func requestVersion(r *http.Request) string {
	for rest := r.URL.RawQuery; rest != ""; {
		var pair string
		pair, rest, _ = strings.Cut(rest, "&")
		if value, ok := strings.CutPrefix(pair, "v="); ok {
			return value
		}
	}
	return ""
}

// access applies the clip policy for the request's viewer in one query.
func (a *API) access(r *http.Request, id string, policy clips.Policy) (*clips.Media, error) {
	viewer, err := a.Sessions.ReadViewer(r)
	if err != nil {
		return nil, err
	}
	return a.Clips.Access(r.Context(), id, viewer, policy)
}

// getClipSource serves the default playback tier: the trim cut when there is
// one, else the stored source, so trimmed-away footage never serves from a
// public URL.
func (a *API) getClipSource(w http.ResponseWriter, r *http.Request, id string) error {
	m, err := a.access(r, id, clips.PolicyStream)
	if err != nil {
		return err
	}
	asset, ok := m.Playback()
	if !ok {
		return httpx.NotFound("Source unavailable")
	}
	return serveRanged(w, r, rangedFile{
		store: a.Storage.Clips, key: asset.Key, contentType: asset.ContentType,
		etag: asset.ETag("src"), cacheControl: clips.VideoCacheControl(m.Subject, requestVersion(r), asset.Key),
		unavailable: "Source unavailable",
	})
}

// Original video and waveform both include footage outside the published
// cut. Only the owner and admins may fetch them, even on a public clip.
func (a *API) editorAsset(selectAsset func(*clips.Media) (clips.Asset, bool), prefix, unavailable string) httpx.HandlerFunc {
	return httpx.WithUUID("clipId", func(w http.ResponseWriter, r *http.Request, id string) error {
		m, err := a.access(r, id, clips.PolicyOwnerAsset)
		if err != nil {
			return err
		}
		if !m.CanManage() {
			return httpx.NotFound()
		}
		asset, ok := selectAsset(m)
		if !ok {
			return httpx.NotFound(unavailable)
		}
		return serveRanged(w, r, rangedFile{
			store: a.Storage.Clips, key: asset.Key, contentType: asset.ContentType,
			etag: asset.ETag(prefix), cacheControl: privateMediaCache, unavailable: unavailable,
		})
	})
}

// getClipRendition serves one encoded tier. The clip and the rendition come
// from one query.
func (a *API) getClipRendition(w http.ResponseWriter, r *http.Request, id string) error {
	name := r.PathValue("name")
	if n := utf8.RuneCountInString(name); n < 1 || n > 64 {
		return httpx.ValidationFailed("path parameters", httpx.Issue{Path: "name", Message: "Must be between 1 and 64 characters"})
	}
	viewer, err := a.Sessions.ReadViewer(r)
	if err != nil {
		return err
	}
	asset, subject, err := a.Clips.AccessRendition(r.Context(), id, name, viewer)
	if err != nil {
		return err
	}
	return serveRanged(w, r, rangedFile{
		store: a.Storage.Clips, key: asset.Key, contentType: asset.ContentType,
		etag:         asset.ETag("rnd"),
		cacheControl: clips.VideoCacheControl(subject, requestVersion(r), asset.Key),
		unavailable:  "Rendition unavailable",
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
func (a *API) getClipThumbnail(w http.ResponseWriter, r *http.Request, id string) error {
	q := httpx.NewQuery(r)
	width, _ := strconv.Atoi(q.Enum("w", "0", thumbnailWidths...))
	if err := q.Err(); err != nil {
		return err
	}
	m, err := a.access(r, id, clips.PolicyOwnerAsset)
	if err != nil {
		return err
	}
	if m.ThumbKey == nil && m.Status == clips.StatusPending {
		key, preview, err := a.Clips.UploadPreview(r.Context(), id, m.AuthorID)
		if err != nil {
			return err
		}
		if len(preview) > 0 {
			etag := clips.ThumbnailETag(key)
			w.Header().Set("Cache-Control", privateMediaCache)
			w.Header().Set("ETag", etag)
			if httpx.IfNoneMatch(r, etag) {
				w.WriteHeader(http.StatusNotModified)
				return nil
			}
			w.Header().Set("Content-Type", "image/jpeg")
			w.Header().Set("Content-Length", strconv.Itoa(len(preview)))
			_, err = w.Write(preview)
			return err
		}
	}
	if m.ThumbKey == nil {
		return httpx.NotFound("No thumbnail")
	}
	header := w.Header()
	version := requestVersion(r)
	// "*" matches whatever the client holds, which may be the fallback.
	anyTag := httpx.IfNoneMatchAny(r)

	// Variants are immutable. Each candidate is checked against its own
	// validator before it is opened, falling back to the JPEG for a missing
	// WebP. The cache header is set once it is known which file answers:
	// the fallback always revalidates, so the WebP replaces it once made,
	// and an error is never kept as fresh.
	for {
		key := *m.ThumbKey
		if width != 0 {
			key = media.ThumbnailVariantKey(key, width)
		}
		etag := clips.ThumbnailETag(key)
		if httpx.IfNoneMatch(r, etag) {
			// The client holds this very file: the validator names the
			// poster's version and the width, so what it has is the right
			// picture even if storage has since lost the variant. Storage
			// is not asked. Under "*" that is not known, and the answer
			// revalidates.
			fresh := version
			if anyTag {
				fresh = ""
			}
			header["Cache-Control"] = headerValue(clips.ThumbnailCacheControl(m.Subject, fresh, *m.ThumbKey))
			header["Etag"] = headerValue(etag)
			w.WriteHeader(http.StatusNotModified)
			return nil
		}
		obj, err := openMedia(r, a.Storage.Thumbnails, key)
		if width != 0 && missingObject(err) {
			width, version = 0, ""
			continue
		}
		if missingObject(err) {
			return httpx.NotFound("No thumbnail")
		}
		if err != nil {
			return err
		}
		defer closeMedia(obj)
		header["Cache-Control"] = headerValue(clips.ThumbnailCacheControl(m.Subject, version, *m.ThumbKey))
		header["Etag"] = headerValue(etag)
		sendWhole(w, r, obj, obj.ContentType)
		return nil
	}
}

// downloadClip sends the published bytes as a resumable attachment, supporting
// Range, If-Range and If-None-Match identically to getClipSource.
func (a *API) downloadClip(w http.ResponseWriter, r *http.Request, id string) error {
	m, err := a.access(r, id, clips.PolicyOwnerAsset)
	if err != nil {
		return err
	}
	asset, ok := m.Playback()
	if !ok {
		return httpx.NotFound("Unknown download")
	}
	w.Header()["Content-Disposition"] = headerValue(clips.ContentDisposition(m.DownloadFilename()))
	return serveRanged(w, r, rangedFile{
		store:        a.Storage.Clips,
		key:          asset.Key,
		contentType:  asset.ContentType,
		etag:         asset.ETag("src"),
		cacheControl: m.CacheControl(),
		unavailable:  "Download unavailable",
	})
}
