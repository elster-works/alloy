package adminapi

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"

	"github.com/elster-works/funkbild/server/internal/clips"
	"github.com/elster-works/funkbild/server/internal/config"
	"github.com/elster-works/funkbild/server/internal/httpx"
	"github.com/elster-works/funkbild/server/internal/storage"
	"github.com/elster-works/funkbild/server/internal/web/linkpreview"
)

const publicMetaCacheControl = "public, max-age=60, stale-while-revalidate=300"

var allowedClipContentTypes = []string{"video/mp4", "image/jpeg", "image/png", "image/webp"}

type wellKnownEndpoints struct {
	API string `json:"api"`
	Web string `json:"web"`
}

type wellKnownDocument struct {
	Product    string             `json:"product"`
	Version    string             `json:"version"`
	APIVersion int                `json:"apiVersion"`
	Endpoints  wellKnownEndpoints `json:"endpoints"`
}

// getWellKnown serves /.well-known/funkbild: public, unauthenticated instance
// discovery with the server's canonical API and web base URLs.
func (a *API) getWellKnown(w http.ResponseWriter, r *http.Request) error {
	w.Header().Set("Cache-Control", "no-store")
	if w.Header().Get("Access-Control-Allow-Origin") == "" {
		w.Header().Set("Access-Control-Allow-Origin", "*")
	}
	origin := linkpreview.Origin(a.PublicServerURL)
	return httpx.OK(w, wellKnownDocument{
		Product:    "funkbild",
		Version:    a.Version,
		APIVersion: 1,
		Endpoints: wellKnownEndpoints{
			API: origin + "/api/v1",
			Web: origin,
		},
	})
}

// instanceInfo is the InstanceInfo schema.
type instanceInfo struct {
	Version                   string              `json:"version"`
	UploadLimits              config.UploadLimits `json:"uploadLimits"`
	UploadChunkSizeBytes      int64               `json:"uploadChunkSizeBytes"`
	UploadTTLSec              int                 `json:"uploadTtlSec"`
	AllowedClipContentTypes   []string            `json:"allowedClipContentTypes"`
	GameIdentificationEnabled bool                `json:"gameIdentificationEnabled"`
}

func weakJSONETag(prefix string, v any) string {
	raw, err := json.Marshal(v)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(raw)
	return `W/"` + prefix + "-" + hex.EncodeToString(sum[:8]) + `"`
}

// getInstance is public metadata with no session-specific data. It sets
// its own Cache-Control so the private default adds no Vary: Cookie.
func (a *API) getInstance(w http.ResponseWriter, r *http.Request) error {
	info := instanceInfo{
		Version:                   a.Version,
		UploadLimits:              a.Config.UploadLimits(),
		UploadChunkSizeBytes:      storage.UploadPartSize,
		UploadTTLSec:              a.Config.Limits().UploadTTLSec,
		AllowedClipContentTypes:   allowedClipContentTypes,
		GameIdentificationEnabled: a.Config.GameIdentification().Active(),
	}
	w.Header().Set("Cache-Control", publicMetaCacheControl)
	return httpx.OKWithETag(w, r, weakJSONETag("inst", info), info)
}

func (a *API) getPublicAuthConfig(w http.ResponseWriter, r *http.Request) error {
	cfg := a.PublicAuthConfig()
	w.Header().Set("Cache-Control", publicMetaCacheControl)
	return httpx.OKWithETag(w, r, weakJSONETag("auth", cfg), cfg)
}

// listLoginBackdrops picks at random on every request, so it is never
// cached. It is empty while the login backdrop is off, and the login page
// then shows the plain background.
func (a *API) listLoginBackdrops(w http.ResponseWriter, r *http.Request) error {
	w.Header().Set("Cache-Control", "no-store")
	var items []clips.LoginBackdrop
	if a.Config.Appearance().LoginSplash.Enabled {
		var err error
		if items, err = a.Clips.LoginBackdrops(r.Context()); err != nil {
			return err
		}
	}
	return httpx.OK(w, httpx.NewItems(items))
}
