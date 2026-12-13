// Package mediaapi serves the operations tagged `media` in api/openapi.yaml:
// clip bytes (playback source, original, waveform, renditions, thumbnail,
// download), user and game image assets, and the oEmbed document.
//
// This is the server's byte path. Files go from an *os.File straight to the
// response with httpx.Copy, which copies in pieces under a rolling write
// deadline and still reaches the connection's ReadFrom and so sendfile; Range is evaluated here rather than through http.ServeContent
// because the spec's rules (one range only, a JSON 416, If-Range by exact
// string, no If-Modified-Since) differ from it. Clip routes run one SQL
// statement (plus the request's cached session lookup when a cookie is sent);
// image assets run none.
package mediaapi

import (
	"net/http"

	"github.com/zekurio/alloy/server/internal/auth"
	"github.com/zekurio/alloy/server/internal/clips"
	"github.com/zekurio/alloy/server/internal/config"
	"github.com/zekurio/alloy/server/internal/httpx"
	"github.com/zekurio/alloy/server/internal/storage"
	"github.com/zekurio/alloy/server/internal/web/linkpreview"
)

// Deps is what the media routes need.
type Deps struct {
	Clips    *clips.Store
	Storage  *storage.Storage
	Sessions *auth.Sessions
	Config   *config.Store
	// PublicServerURL is env.PublicServerURL: oEmbed resolves permalinks
	// against it and writes profile URLs with its origin.
	PublicServerURL string
}

// API holds the media handlers.
type API struct {
	clips      *clips.Store
	clipFiles  *storage.Store
	thumbFiles *storage.Store
	assetFiles *storage.Store
	sessions   *auth.Sessions
	config     *config.Store
	publicURL  string
	origin     string
}

// New builds the handlers.
func New(d Deps) *API {
	return &API{
		clips:      d.Clips,
		clipFiles:  d.Storage.Clips,
		thumbFiles: d.Storage.Thumbnails,
		assetFiles: d.Storage.Assets,
		sessions:   d.Sessions,
		config:     d.Config,
		publicURL:  d.PublicServerURL,
		origin:     linkpreview.Origin(d.PublicServerURL),
	}
}

// Register adds the v1 operations. A GET
// pattern also answers HEAD.
func (a *API) Register(r *httpx.Router) {
	gate := httpx.Use(a.sessions.BrowseGate(a.config.RequireAuthToBrowse))

	// Playback, renditions and thumbnails stay reachable anonymously while
	// sign-in is required to browse: shared links and the login backdrop
	// load them.
	r.Handle("getClipSource", "GET", "/clips/{clipId}/media/source", a.getClipSource)
	r.Handle("getClipOriginal", "GET", "/clips/{clipId}/media/original", a.getClipOriginal, gate)
	r.Handle("getClipWaveform", "GET", "/clips/{clipId}/media/waveform", a.getClipWaveform, gate)
	r.Handle("getClipRendition", "GET", "/clips/{clipId}/media/renditions/{name}", a.getClipRendition)
	r.Handle("getClipThumbnail", "GET", "/clips/{clipId}/media/thumbnail", a.getClipThumbnail)
	r.Handle("downloadClip", "GET", "/clips/{clipId}/media/download", a.downloadClip, gate)
	r.Handle("getUserAsset", "GET", "/assets/users/{key...}", a.getUserAsset)
	r.Handle("getGameAsset", "GET", "/assets/games/{key...}", a.getGameAsset)
	r.Handle("getOEmbed", "GET", "/oembed", a.getOEmbed)
}

// viewer is the request's signed-in account, nil when signed out. A disabled
// account is passed on as is: the access policy grants it nothing. The
// lookup only queries when a session cookie is sent, and is cached for the
// request, so the browse gate and the handler share it.
func (a *API) viewer(r *http.Request) (*auth.User, error) {
	data, err := a.sessions.Get(r)
	if err != nil || data == nil {
		return nil, err
	}
	return &data.User, nil
}
