package adminapi

import (
	"net/http"

	"github.com/zekurio/alloy/server/internal/api/adminapi/instance"
	"github.com/zekurio/alloy/server/internal/config"
	"github.com/zekurio/alloy/server/internal/httpx"
	"github.com/zekurio/alloy/server/internal/web/linkpreview"
)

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

// getWellKnown serves /.well-known/alloy: public, unauthenticated instance
// discovery with the server's canonical API and web base URLs.
func (a *API) getWellKnown(w http.ResponseWriter, r *http.Request) error {
	w.Header().Set("Cache-Control", "no-store")
	if w.Header().Get("Access-Control-Allow-Origin") == "" {
		w.Header().Set("Access-Control-Allow-Origin", "*")
	}
	origin := linkpreview.Origin(a.deps.PublicServerURL)
	return httpx.OK(w, wellKnownDocument{
		Product:    "alloy",
		Version:    a.deps.Version,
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
	GameIdentificationEnabled bool                `json:"gameIdentificationEnabled"`
}

// getInstance is public metadata with no session-specific data. It sets
// its own Cache-Control so the private default adds no Vary: Cookie.
func (a *API) getInstance(w http.ResponseWriter, r *http.Request) error {
	w.Header().Set("Cache-Control", "private, no-store")
	return httpx.OK(w, instanceInfo{
		Version:                   a.deps.Version,
		UploadLimits:              a.deps.Config.UploadLimits(),
		GameIdentificationEnabled: a.deps.Config.GameIdentification().Active(),
	})
}

func (a *API) getPublicAuthConfig(w http.ResponseWriter, r *http.Request) error {
	return httpx.OK(w, a.deps.PublicAuthConfig())
}

// listLoginBackdrops picks at random on every request, so it is never
// cached. It is empty while the login backdrop is off, and the login page
// then shows the plain background.
func (a *API) listLoginBackdrops(w http.ResponseWriter, r *http.Request) error {
	w.Header().Set("Cache-Control", "no-store")
	var items []instance.LoginBackdrop
	if a.deps.Config.Appearance().LoginSplash.Enabled {
		var err error
		if items, err = instance.LoginBackdrops(r.Context(), a.deps.Pool); err != nil {
			return err
		}
	}
	return httpx.OK(w, httpx.NewItems(items))
}
