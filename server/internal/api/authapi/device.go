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
	"unicode"
	"unicode/utf8"

	"github.com/zekurio/alloy/server/internal/auth"
	"github.com/zekurio/alloy/server/internal/httpx"
	"github.com/zekurio/alloy/server/internal/webauthn"
)

const devicePurpose = "device-link"

var (
	deviceState    = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)
	deviceDigest   = regexp.MustCompile(`^[A-Za-z0-9_-]{43}$`)
	deviceVerifier = regexp.MustCompile(`^[A-Za-z0-9._~-]{43,128}$`)
)

// The client binds an ephemeral port on loopback (IPv4 127.0.0.1 or IPv6 [::1]).
// Compare the literal spelling, including the path, rather than normalizing a
// URL that the browser and the server might parse differently.
func deviceCallback(raw string) bool {
	var port string
	switch {
	case strings.HasPrefix(raw, "http://127.0.0.1:"):
		port = strings.TrimPrefix(raw, "http://127.0.0.1:")
	case strings.HasPrefix(raw, "http://[::1]:"):
		port = strings.TrimPrefix(raw, "http://[::1]:")
	default:
		return false
	}
	port, ok := strings.CutSuffix(port, "/callback")
	if !ok || len(port) < 4 || len(port) > 5 || port[0] == '0' {
		return false
	}
	n, err := strconv.ParseUint(port, 10, 16)
	return err == nil && n >= 1024
}

func validDeviceScope(raw string) bool {
	return raw == "" || raw == auth.ScopeFull || raw == auth.ScopeUploadDraft
}

func deviceParameters(values url.Values) (url.Values, error) {
	v := httpx.NewValidator("device sign-in")
	v.Check(len(values["redirect_uri"]) == 1 && deviceCallback(values.Get("redirect_uri")), "redirect_uri", "Invalid loopback callback")
	v.Check(len(values["state"]) == 1 && deviceState.MatchString(values.Get("state")), "state", "Invalid state")
	v.Check(len(values["code_challenge"]) == 1 && deviceDigest.MatchString(values.Get("code_challenge")), "code_challenge", "Expected a PKCE S256 challenge")
	v.Check(len(values["code_challenge_method"]) == 1 && values.Get("code_challenge_method") == "S256", "code_challenge_method", "Expected S256")
	v.Check(len(values["scope"]) <= 1 && validDeviceScope(values.Get("scope")), "scope", "Must be full or upload_draft")
	if err := v.Err(); err != nil {
		return nil, err
	}
	out := url.Values{
		"redirect_uri":          values["redirect_uri"],
		"state":                 values["state"],
		"code_challenge":        values["code_challenge"],
		"code_challenge_method": values["code_challenge_method"],
	}
	if scope := values.Get("scope"); scope == auth.ScopeUploadDraft {
		out["scope"] = []string{scope}
	}
	return out, nil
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
	params, err := deviceParameters(values)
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
	params, err := deviceParameters(r.PostForm)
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
	viewer, err := a.Sessions.Get(r)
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

	scope := params.Get("scope")
	if scope == "" {
		scope = auth.ScopeFull
	}
	code := auth.RandomToken(32)
	_, err = a.Challenges.Insert(r.Context(), a.Pool, webauthn.NewChallengeRow{
		Purpose:    devicePurpose,
		UserID:     viewer.User.ID,
		Identifier: deviceCodeID(code, params.Get("redirect_uri")),
		Challenge:  params.Get("code_challenge"),
		Payload:    deviceChallengePayload{BrowserSessionID: viewer.Session.ID, Scope: scope},
		TTL:        2 * time.Minute,
	})
	if err != nil {
		return err
	}
	locale := "en"
	if r.PostForm.Get("locale") == "de" {
		locale = "de"
	}
	callback := url.Values{"code": {code}, "state": params["state"], "locale": {locale}}
	return deviceRedirect(w, params.Get("redirect_uri")+"?"+callback.Encode())
}

type deviceChallengePayload struct {
	BrowserSessionID string `json:"browserSessionId"`
	Scope            string `json:"scope"`
}

type exchangeDeviceCodeRequest struct {
	Code         string `json:"code"`
	CodeVerifier string `json:"codeVerifier"`
	RedirectURI  string `json:"redirectUri"`
	DeviceName   string `json:"deviceName"`
}

type deviceSession struct {
	SessionToken string     `json:"sessionToken"`
	Scope        string     `json:"scope"`
	ExpiresAt    httpx.Time `json:"expiresAt"`
}

type deviceSessionUser struct {
	ID          string  `json:"id"`
	Username    string  `json:"username"`
	DisplayName *string `json:"displayName"`
}

type deviceSessionStatus struct {
	ID         string            `json:"id"`
	Scope      string            `json:"scope"`
	DeviceName *string           `json:"deviceName"`
	ExpiresAt  httpx.Time        `json:"expiresAt"`
	User       deviceSessionUser `json:"user"`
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
	v.Check(deviceCallback(body.RedirectURI), "redirectUri", "Invalid loopback callback")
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
	grant := auth.DeviceGrant{DeviceName: sanitizeDeviceName(body.DeviceName), Scope: auth.ScopeFull}
	var payload deviceChallengePayload
	if json.Unmarshal(challenge.Payload, &payload) == nil && httpx.IsUUID(payload.BrowserSessionID) {
		grant.BrowserSessionID = payload.BrowserSessionID
		if payload.Scope == auth.ScopeUploadDraft {
			grant.Scope = auth.ScopeUploadDraft
		}
	} else {
		// Accept legacy string-only payloads created before a rolling upgrade.
		var sessionID string
		if json.Unmarshal(challenge.Payload, &sessionID) == nil && httpx.IsUUID(sessionID) {
			grant.BrowserSessionID = sessionID
		}
	}
	if challenge.UserID == nil || !httpx.IsUUID(grant.BrowserSessionID) {
		return httpx.BadRequest("Invalid or expired code.")
	}
	token, created, err := a.Sessions.CreateDevice(r.Context(), r, *challenge.UserID, grant)
	if errors.Is(err, auth.ErrInactiveAccount) {
		return httpx.Forbidden()
	}
	if err != nil {
		return err
	}
	w.Header().Set("Cache-Control", "private, no-store")
	return httpx.OK(w, deviceSession{
		SessionToken: token,
		Scope:        created.Session.Scope,
		ExpiresAt:    httpx.Time(created.Session.ExpiresAt),
	})
}

func (a *API) getDeviceSession(w http.ResponseWriter, r *http.Request) error {
	viewer := auth.Viewer(r)
	return httpx.OK(w, deviceSessionStatus{
		ID:         viewer.Session.ID,
		Scope:      viewer.Session.Scope,
		DeviceName: viewer.Session.DeviceName,
		ExpiresAt:  httpx.Time(viewer.Session.ExpiresAt),
		User: deviceSessionUser{
			ID:          viewer.User.ID,
			Username:    viewer.User.Username,
			DisplayName: viewer.User.DisplayName,
		},
	})
}

func (a *API) revokeCurrentDeviceSession(w http.ResponseWriter, r *http.Request) error {
	viewer := auth.Viewer(r)
	_, err := a.Sessions.DeleteForUser(r.Context(), viewer.User.ID, viewer.Session.ID)
	return httpx.NoContentResult(w, err)
}

// A device name is an optional display label. Drop control and bidi formatting
// characters, collapse whitespace and enforce the database's code point limit.
func sanitizeDeviceName(raw string) string {
	name := strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return ' '
		}
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return -1
		}
		return r
	}, raw)
	runes := []rune(strings.Join(strings.Fields(name), " "))
	return strings.TrimSpace(string(runes[:min(64, len(runes))]))
}
