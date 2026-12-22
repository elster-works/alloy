package authapi

import (
	"encoding/json"
	"errors"
	"mime"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/elster-works/funkbild/server/internal/auth"
	"github.com/elster-works/funkbild/server/internal/httpx"
	"github.com/elster-works/funkbild/server/internal/webauthn"
)

const devicePurpose = "device-link"

var (
	deviceState    = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)
	deviceDigest   = regexp.MustCompile(`^[A-Za-z0-9_-]{43}$`)
	deviceVerifier = regexp.MustCompile(`^[A-Za-z0-9._~-]{43,128}$`)
)

const (
	deviceCallbackPrefix = "http://127.0.0.1:"
	msgDeviceCallback    = "Must be http://127.0.0.1:<port>/callback with a port from 1024 to 65535"
)

// The client binds an ephemeral port on IPv4 loopback. The consent page's CSP
// has to name the callback, and a CSP host source cannot name an IPv6 address,
// so browsers would block the redirect to [::1].
//
// Compare the literal spelling, including the path, rather than normalizing a
// URL that the browser and the server might parse differently.
func deviceCallback(raw string) bool {
	port, ok := strings.CutPrefix(raw, deviceCallbackPrefix)
	if !ok {
		return false
	}
	port, ok = strings.CutSuffix(port, "/callback")
	if !ok || len(port) < 4 || len(port) > 5 || port[0] == '0' {
		return false
	}
	n, err := strconv.ParseUint(port, 10, 16)
	return err == nil && n >= 1024
}

func deviceParameters(values url.Values) (url.Values, auth.PermSet, error) {
	v := httpx.NewValidator("device sign-in")
	v.Check(len(values["redirect_uri"]) == 1 && deviceCallback(values.Get("redirect_uri")), "redirect_uri", msgDeviceCallback)
	v.Check(len(values["state"]) == 1 && deviceState.MatchString(values.Get("state")), "state", "Invalid state")
	v.Check(len(values["code_challenge"]) == 1 && deviceDigest.MatchString(values.Get("code_challenge")), "code_challenge", "Expected a PKCE S256 challenge")
	v.Check(len(values["code_challenge_method"]) == 1 && values.Get("code_challenge_method") == "S256", "code_challenge_method", "Expected S256")
	var requestedPerms []string
	var requestedSet auth.PermSet
	if v.Check(len(values["scope"]) == 1 && len(values.Get("scope")) <= 512, "scope", "Required") {
		var ok bool
		requestedPerms, requestedSet, ok = auth.ParseScopeParam(values.Get("scope"))
		v.Check(ok, "scope", "Must be a space-separated list of valid permissions")
	}
	v.Check(len(values["device_name"]) <= 1 && utf8.RuneCountInString(values.Get("device_name")) <= 256, "device_name", "Must be at most 256 characters")
	if err := v.Err(); err != nil {
		return nil, 0, err
	}
	out := url.Values{
		"redirect_uri":          values["redirect_uri"],
		"state":                 values["state"],
		"code_challenge":        values["code_challenge"],
		"code_challenge_method": values["code_challenge_method"],
		"scope":                 {strings.Join(requestedPerms, " ")},
	}
	if name := auth.CleanLabel(values.Get("device_name")); name != "" {
		out["device_name"] = []string{name}
	}
	return out, requestedSet, nil
}

// Include the exact callback in the lookup key. Using the wrong port cannot
// consume a code, even when the verifier matches.
func deviceCodeID(code, redirectURI string) string {
	return auth.HashToken(code + "\x00" + redirectURI)
}

func deviceRedirect(w http.ResponseWriter, target string) error {
	w.Header().Set("Location", target)
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.WriteHeader(http.StatusFound)
	return nil
}

func (a *API) startDeviceSignIn(w http.ResponseWriter, r *http.Request) error {
	values, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		return httpx.BadRequest("Invalid device login request.")
	}
	params, _, err := deviceParameters(values)
	if err != nil {
		return err
	}
	if a.Identity.SetupRequired() {
		return deviceRedirect(w, "/setup")
	}
	return deviceRedirect(w, "/device/authorize?"+params.Encode())
}

func (a *API) authorizeDevice(w http.ResponseWriter, r *http.Request) error {
	// The global CSRF middleware checks these values when supplied. This
	// form, unlike the native token exchange, must come from a browser.
	if r.Header.Get("Sec-Fetch-Site") != "same-origin" && r.Header.Get("Origin") == "" {
		return httpx.Forbidden()
	}
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/x-www-form-urlencoded" {
		return httpx.UnsupportedMediaType("Expected a form submission")
	}
	if err := r.ParseForm(); err != nil {
		var maxBytes *http.MaxBytesError
		if errors.As(err, &maxBytes) {
			return httpx.PayloadTooLarge("Request body is too large")
		}
		return httpx.BadRequest("Invalid device login request.")
	}
	// ParseForm also collects the URL query. Only accept the posted fields.
	params, requestedSet, err := deviceParameters(r.PostForm)
	if err != nil {
		return err
	}
	if len(r.PostForm["userId"]) != 1 || !httpx.IsUUID(r.PostForm.Get("userId")) || len(r.PostForm["decision"]) != 1 {
		return httpx.BadRequest("Invalid device login request.")
	}
	switch r.PostForm.Get("decision") {
	case "deny":
		callback := url.Values{"error": {"access_denied"}, "state": params["state"]}
		return deviceRedirect(w, params.Get("redirect_uri")+"?"+callback.Encode())
	case "approve":
		// Only explicit approval can issue a code.
	default:
		return httpx.BadRequest("Invalid device login request.")
	}
	if a.Identity.SetupRequired() {
		return deviceRedirect(w, "/setup")
	}
	viewer, err := a.Sessions.GetWeb(r)
	if err != nil {
		return err
	}
	// Another tab may have signed out or switched users since confirmation
	// was displayed. Show the current account before granting access.
	if viewer == nil || r.PostForm.Get("userId") != viewer.User.ID {
		return deviceRedirect(w, "/device/authorize?"+params.Encode())
	}
	if !viewer.User.Active() {
		return httpx.Forbidden()
	}

	selected, ok := auth.ParsePermSet(r.PostForm["permission"])
	if !ok || selected == 0 {
		return httpx.ValidationFailed("device sign-in", httpx.Issue{Path: "permission", Message: "Select at least one valid permission"})
	}
	// Approved permissions must be a subset of both the requested scope and
	// the authorizing user's own permissions.
	if !requestedSet.Contains(selected) {
		return httpx.ValidationFailed("device sign-in", httpx.Issue{Path: "permission", Message: "Includes a permission that was not requested"})
	}
	if !viewer.User.Perms.Contains(selected) {
		return httpx.Forbidden()
	}

	code := auth.RandomToken(32)
	_, err = a.Challenges.Insert(r.Context(), a.Pool, webauthn.NewChallengeRow{
		Purpose:    devicePurpose,
		UserID:     viewer.User.ID,
		Identifier: deviceCodeID(code, params.Get("redirect_uri")),
		Challenge:  params.Get("code_challenge"),
		Payload: deviceChallengePayload{
			BrowserSessionID: viewer.Session.ID,
			Permissions:      selected.Names(),
			DeviceName:       params.Get("device_name"),
		},
		TTL: 2 * time.Minute,
	})
	if err != nil {
		return err
	}
	callback := url.Values{"code": {code}, "state": params["state"]}
	return deviceRedirect(w, params.Get("redirect_uri")+"?"+callback.Encode())
}

type deviceChallengePayload struct {
	BrowserSessionID string   `json:"browserSessionId"`
	Permissions      []string `json:"permissions"`
	DeviceName       string   `json:"deviceName,omitempty"`
}

type exchangeDeviceCodeRequest struct {
	Code         string `json:"code"`
	CodeVerifier string `json:"codeVerifier"`
	RedirectURI  string `json:"redirectUri"`
	DeviceName   string `json:"deviceName"`
}

type deviceSession struct {
	SessionToken string     `json:"sessionToken"`
	Permissions  []string   `json:"permissions"`
	ExpiresAt    httpx.Time `json:"expiresAt"`
}

type tokenUser struct {
	ID          string  `json:"id"`
	Username    string  `json:"username"`
	DisplayName *string `json:"displayName"`
}

type tokenStatus struct {
	ID          string      `json:"id"`
	Kind        string      `json:"kind"`
	Name        *string     `json:"name"`
	Permissions []string    `json:"permissions"`
	ExpiresAt   *httpx.Time `json:"expiresAt"`
	User        tokenUser   `json:"user"`
}

func (a *API) exchangeDeviceCode(w http.ResponseWriter, r *http.Request) error {
	// Only the native HTTP client receives a bearer token. No browser
	// credentials or fetches, even from a trusted web origin.
	if r.Header.Get("Cookie") != "" || r.Header.Get("Origin") != "" || r.Header.Get("Sec-Fetch-Site") != "" || a.Identity.SetupRequired() {
		return httpx.Forbidden()
	}
	var body exchangeDeviceCodeRequest
	if err := httpx.DecodeJSON(r, &body); err != nil {
		return err
	}
	v := httpx.NewValidator("request body")
	v.Check(deviceCallback(body.RedirectURI), "redirectUri", msgDeviceCallback)
	v.Check(deviceDigest.MatchString(body.Code), "code", "Invalid device login code")
	v.Check(deviceVerifier.MatchString(body.CodeVerifier), "codeVerifier", "Invalid PKCE verifier")
	v.Check(utf8.RuneCountInString(body.DeviceName) <= 256, "deviceName", "Must be at most 256 characters")
	if err := v.Err(); err != nil {
		return err
	}

	// A single DELETE matches both hashes and the deadline. A wrong
	// verifier cannot redeem the code or invalidate the client's attempt.
	challenge, err := a.Challenges.Consume(r.Context(), a.Pool, webauthn.ChallengeMatch{
		Purpose:    devicePurpose,
		Identifier: deviceCodeID(body.Code, body.RedirectURI),
		Challenge:  auth.HashToken(body.CodeVerifier),
	})
	if errors.Is(err, webauthn.ErrChallengeExpired) {
		return httpx.BadRequest("Invalid or expired code.")
	}
	if err != nil {
		return err
	}
	var payload deviceChallengePayload
	if json.Unmarshal(challenge.Payload, &payload) != nil || !httpx.IsUUID(payload.BrowserSessionID) || challenge.UserID == nil {
		return httpx.BadRequest("Invalid or expired code.")
	}
	perms, ok := auth.ParsePermSet(payload.Permissions)
	if !ok || perms == 0 {
		return httpx.BadRequest("Invalid or expired code.")
	}
	// Prefer the name shown on the consent screen; fall back to the exchange
	// payload only when none was sent at authorization time.
	deviceName := payload.DeviceName
	if deviceName == "" {
		deviceName = auth.CleanLabel(body.DeviceName)
	}
	token, created, err := a.Sessions.CreateDevice(r.Context(), r, *challenge.UserID, auth.DeviceGrant{
		BrowserSessionID: payload.BrowserSessionID,
		DeviceName:       deviceName,
		Perms:            perms,
	})
	if errors.Is(err, auth.ErrInactiveAccount) || errors.Is(err, auth.ErrSessionEnded) || errors.Is(err, auth.ErrPermissionNotHeld) {
		return httpx.Forbidden()
	}
	if err != nil {
		return err
	}
	w.Header().Set("Cache-Control", "private, no-store")
	return httpx.OK(w, deviceSession{
		SessionToken: token,
		Permissions:  created.EffectivePerms().Names(),
		ExpiresAt:    httpx.Time(created.Session.ExpiresAt),
	})
}

func (a *API) getCurrentToken(w http.ResponseWriter, r *http.Request) error {
	viewer := auth.Viewer(r)
	return httpx.OK(w, tokenStatus{
		ID:          viewer.Session.ID,
		Kind:        viewer.Session.ClientKind,
		Name:        viewer.Session.DeviceName,
		Permissions: viewer.EffectivePerms().Names(),
		ExpiresAt:   httpx.TimePtr(viewer.Session.ExpiresAtPtr()),
		User: tokenUser{
			ID:          viewer.User.ID,
			Username:    viewer.User.Username,
			DisplayName: viewer.User.DisplayName,
		},
	})
}

func (a *API) revokeCurrentToken(w http.ResponseWriter, r *http.Request) error {
	viewer := auth.Viewer(r)
	var err error
	if viewer.Session.ClientKind == auth.ClientKindAPIToken {
		_, err = a.Sessions.DeleteAPITokenForUser(r.Context(), viewer.User.ID, viewer.Session.ID)
	} else {
		_, err = a.Sessions.DeleteForUser(r.Context(), viewer.User.ID, viewer.Session.ID)
	}
	return httpx.NoContentResult(w, err)
}
