// Package mediaapi serves the operations tagged `media` in api/openapi.yaml:
// clip bytes (playback source, original, waveform, renditions, thumbnail,
// download), user and game image assets, and the oEmbed document.
//
// httpx.Copy streams files under a rolling write deadline and can use
// sendfile. The API has its own Range rules: one range, a JSON 416, exact
// If-Range matching and no If-Modified-Since. Clip routes run one query
// plus a cached session lookup for a cookie. Image assets need no queries.
package mediaapi

import (
	"github.com/elster-works/funkbild/server/internal/auth"
	"github.com/elster-works/funkbild/server/internal/clips"
	"github.com/elster-works/funkbild/server/internal/config"
	"github.com/elster-works/funkbild/server/internal/httpx"
	"github.com/elster-works/funkbild/server/internal/storage"
	"github.com/elster-works/funkbild/server/internal/web/linkpreview"
)

// API holds the media handlers.
type API struct {
	Clips    *clips.Store
	Storage  *storage.Storage
	Sessions *auth.Sessions
	Config   *config.Store
	// PublicServerURL is env.PublicServerURL: oEmbed resolves permalinks
	// against it and writes profile URLs with its origin.
	PublicServerURL string
	origin          string
}

// Register adds the v1 operations. GET patterns also answer HEAD.
func (a API) Register(r *httpx.Router) {
	a.origin = linkpreview.Origin(a.PublicServerURL)
	gate := httpx.Use(a.Sessions.BrowseGate(a.Config.RequireAuthToBrowse))
	optional := httpx.Use(a.Sessions.Optional())

	// Playback, renditions and thumbnails stay reachable anonymously while
	// sign-in is required to browse: shared links and the login backdrop
	// load them.
	r.Handle("getClipSource", "GET", "/clips/{clipId}/media/source", httpx.WithUUID("clipId", a.getClipSource), optional)
	r.Handle("getClipOriginal", "GET", "/clips/{clipId}/media/original", a.editorAsset((*clips.Media).Original, "orig", "Source unavailable"), gate)
	r.Handle("getClipWaveform", "GET", "/clips/{clipId}/media/waveform", a.editorAsset((*clips.Media).Waveform, "wfm", "Waveform unavailable"), gate)
	r.Handle("getClipRendition", "GET", "/clips/{clipId}/media/renditions/{name}", httpx.WithUUID("clipId", a.getClipRendition), optional)
	r.Handle("getClipThumbnail", "GET", "/clips/{clipId}/media/thumbnail", httpx.WithUUID("clipId", a.getClipThumbnail), optional)
	r.Handle("downloadClip", "GET", "/clips/{clipId}/media/download", httpx.WithUUID("clipId", a.downloadClip), gate)
	r.Handle("getUserAsset", "GET", "/assets/users/{key...}", a.getUserAsset)
	r.Handle("getGameAsset", "GET", "/assets/games/{key...}", a.getGameAsset)
	r.Handle("getOEmbed", "GET", "/oembed", a.getOEmbed)
}
