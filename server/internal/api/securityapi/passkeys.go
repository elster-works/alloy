package securityapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/elster-works/funkbild/server/internal/api/passkeys"
	"github.com/elster-works/funkbild/server/internal/auth"
	"github.com/elster-works/funkbild/server/internal/httpx"
	"github.com/elster-works/funkbild/server/internal/identity"
	"github.com/elster-works/funkbild/server/internal/webauthn"
)

func (a *API) listPasskeys(w http.ResponseWriter, r *http.Request) error {
	items, err := a.Identity.ListPasskeys(r.Context(), auth.ViewerID(r))
	return httpx.OKResult(w, httpx.NewItems(items), err)
}

// startPasskeyRegistration does not check whether passkeys are enabled: a
// user may keep their passkeys current while passkey sign-in is off.
func (a *API) startPasskeyRegistration(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	viewer := &auth.Viewer(r).User
	ceremony, err := webauthn.ChallengeContext(a.PublicServerURL, r.Header.Get("Origin"), a.TrustedOrigins)
	if err != nil {
		return startFailed(err)
	}
	stored, err := a.Identity.PasskeyCredentials(ctx, viewer.ID)
	if err != nil {
		return err
	}
	user := webauthn.User{ID: viewer.ID, Username: viewer.Username}
	options, err := webauthn.NewRegistrationOptions(ceremony, user, stored)
	if err != nil {
		return startFailed(err)
	}
	// A user id alone marks a signed-in account adding a passkey.
	payload := webauthn.RegistrationPayload{UserID: &user.ID, Context: ceremony}
	out, err := passkeys.Start(ctx, a.Pool, a.Challenges, options, payload)
	return httpx.OKResult(w, out, err)
}

// startFailed is the 400 for options that could not be built: a public
// server URL that is not a URL, or a stored credential id that is not
// base64url.
func startFailed(err error) error {
	return httpx.BadRequest("Could not start passkey registration.").WithCause(err)
}

// createPasskeyRequest is the CreateMyPasskeyRequest schema. challengeId and
// name are decoded by hand so every problem is reported at once.
type createPasskeyRequest struct {
	ChallengeID json.RawMessage               `json:"challengeId"`
	Response    webauthn.RegistrationResponse `json:"response"`
	Name        json.RawMessage               `json:"name"`
}

func (a *API) createPasskey(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	userID := auth.ViewerID(r)

	var body createPasskeyRequest
	if err := httpx.DecodeJSON(r, &body); err != nil {
		return err
	}
	v := httpx.NewValidator("request body")
	challengeID := uuidField(v, "challengeId", body.ChallengeID)
	body.Response.Validate(v, "response")
	name := passkeyName(v, body.Name, false)
	if err := v.Err(); err != nil {
		return err
	}

	credential, payload, err := passkeys.Finish(ctx, a.Pool, a.Challenges, challengeID, &body.Response)
	if err != nil {
		return err
	}
	// Link and recovery registrations finish where their secrets are used
	// up, and sign-up creates an account; only this account's own
	// add-a-passkey challenge is accepted here.
	if payload.UserID == nil || *payload.UserID != userID ||
		payload.LinkID != nil || payload.RecoveryHash != nil || payload.Username != nil {
		return httpx.BadRequest("Invalid passkey registration request.").WithCode("invalid_passkey_registration")
	}

	created, err := a.Identity.AddPasskey(ctx, userID, auth.Viewer(r).Session.ID, credential, name)
	if err != nil {
		return err
	}
	return httpx.Created(w, created)
}

// updatePasskeyRequest is the UpdateMyPasskeyRequest schema.
type updatePasskeyRequest struct {
	Name json.RawMessage `json:"name"`
}

func (a *API) updatePasskey(w http.ResponseWriter, r *http.Request, passkeyID string) error {
	var body updatePasskeyRequest
	if err := httpx.DecodeJSON(r, &body); err != nil {
		return err
	}
	v := httpx.NewValidator("request body")
	name := passkeyName(v, body.Name, true)
	if err := v.Err(); err != nil {
		return err
	}
	updated, err := a.Identity.RenamePasskey(r.Context(), auth.ViewerID(r), passkeyID, name)
	return httpx.OKResult(w, updated, err)
}

func (a *API) deletePasskey(w http.ResponseWriter, r *http.Request, passkeyID string) error {
	return httpx.NoContentResult(w, a.Identity.DeletePasskey(r.Context(), auth.ViewerID(r), passkeyID))
}

// uuidField reads a required uuid string member, lowercased.
func uuidField(v *httpx.Validator, path string, raw json.RawMessage) string {
	if raw == nil {
		v.Add(path, "Required")
		return ""
	}
	var s string
	if string(raw) == "null" || json.Unmarshal(raw, &s) != nil {
		v.Add(path, "Expected string")
		return ""
	}
	if !v.Check(httpx.IsUUID(s), path, "Expected a UUID") {
		return ""
	}
	return strings.ToLower(s)
}

// passkeyName reads a passkey name member: a string or null, absent only
// when not required. It returns the name as identity.NormalizePasskeyName
// leaves it: trimmed, nil when blank, null or absent.
func passkeyName(v *httpx.Validator, raw json.RawMessage, required bool) *string {
	if raw == nil {
		if required {
			v.Add("name", "Required")
		}
		return nil
	}
	var value *string
	if json.Unmarshal(raw, &value) != nil {
		v.Add("name", "Expected string")
		return nil
	}
	name, err := identity.NormalizePasskeyName(value)
	if err != nil {
		v.Add("name", fmt.Sprintf("Must be at most %d characters", identity.PasskeyNameMaxLength))
		return nil
	}
	return name
}
