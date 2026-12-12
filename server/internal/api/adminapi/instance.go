package adminapi

import (
	"net/http"

	"github.com/zekurio/alloy/server/internal/api/adminapi/instance"
	"github.com/zekurio/alloy/server/internal/config"
	"github.com/zekurio/alloy/server/internal/httpx"
)

type instanceFeatures struct {
	DesktopSignIn bool `json:"desktopSignIn"`
}

// instanceInfo is the InstanceInfo schema.
type instanceInfo struct {
	Product                   string              `json:"product"`
	Features                  instanceFeatures    `json:"features"`
	Version                   string              `json:"version"`
	UploadLimits              config.UploadLimits `json:"uploadLimits"`
	GameIdentificationEnabled bool                `json:"gameIdentificationEnabled"`
}

// getInstance is public metadata with no session-specific data. It sets
// its own Cache-Control so the private default adds no Vary: Cookie.
func (a *API) getInstance(w http.ResponseWriter, r *http.Request) error {
	w.Header().Set("Cache-Control", "private, no-store")
	return httpx.OK(w, instanceInfo{
		Product:                   "alloy",
		Features:                  instanceFeatures{DesktopSignIn: true},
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
