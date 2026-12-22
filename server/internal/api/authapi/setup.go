package authapi

import (
	"net/http"

	"github.com/elster-works/funkbild/server/internal/httpx"
)

func (a *API) getSetupStatus(w http.ResponseWriter, r *http.Request) error {
	return httpx.OK(w, a.Identity.SetupStatus(a.hasSetupAccess(r)))
}

type verifySetupTokenRequest struct {
	Token *string `json:"token"`
}

func (a *API) verifySetupToken(w http.ResponseWriter, r *http.Request) error {
	var body verifySetupTokenRequest
	if err := httpx.DecodeJSON(r, &body); err != nil {
		return err
	}
	v := httpx.NewValidator("request body")
	token := requiredTrimmed(v, "token", body.Token)
	if err := v.Err(); err != nil {
		return err
	}
	status, err := a.Identity.VerifySetupToken(token)
	if err != nil {
		return err
	}
	// The access cookie rides on this response; the status already reports
	// the access it grants.
	http.SetCookie(w, a.Identity.SetupAccessCookieFor(a.secureCookies()))
	return httpx.OK(w, status)
}
