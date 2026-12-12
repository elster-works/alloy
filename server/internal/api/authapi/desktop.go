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

const desktopPurpose = "desktop-link"

var (
	desktopState    = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)
	desktopDigest   = regexp.MustCompile(`^[A-Za-z0-9_-]{43}$`)
	desktopVerifier = regexp.MustCompile(`^[A-Za-z0-9._~-]{43,128}$`)
)

// The host binds an ephemeral port on this exact address. Compare the
// literal spelling, including the path, rather than normalizing a URL that
// the browser and the server might parse differently.
func desktopCallback(raw string) bool {
	port, ok := strings.CutPrefix(raw, "http://127.0.0.1:")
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

func desktopParameters(values url.Values) (url.Values, error) {
	v := httpx.NewValidator("desktop sign-in")
	v.Check(len(values["redirect_uri"]) == 1 && desktopCallback(values.Get("redirect_uri")), "redirect_uri", "Invalid loopback callback")
	v.Check(len(values["state"]) == 1 && desktopState.MatchString(values.Get("state")), "state", "Invalid state")
	v.Check(len(values["code_challenge"]) == 1 && desktopDigest.MatchString(values.Get("code_challenge")), "code_challenge", "Expected a PKCE S256 challenge")
	v.Check(len(values["code_challenge_method"]) == 1 && values.Get("code_challenge_method") == "S256", "code_challenge_method", "Expected S256")
	if err := v.Err(); err != nil {
		return nil, err
	}
	return url.Values{
		"redirect_uri":          values["redirect_uri"],
		"state":                 values["state"],
		"code_challenge":        values["code_challenge"],
		"code_challenge_method": values["code_challenge_method"],
	}, nil
}

// Include the exact callback in the lookup key. Using the wrong port cannot
// consume a code, even when the verifier matches.
func desktopCodeID(code, redirectURI string) string {
	return auth.HashToken(code + "\x00" + redirectURI)
}

func desktopRedirect(w http.ResponseWriter, target string) error {
	w.Header().Set("Location", target)
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.WriteHeader(http.StatusFound)
	return nil
}

func (a *API) startDesktopSignIn(w http.ResponseWriter, r *http.Request) error {
	values, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		return httpx.BadRequest("Invalid desktop login request.")
	}
	params, err := desktopParameters(values)
	if err != nil {
		return err
	}
	if a.identity.SetupRequired() {
		return desktopRedirect(w, "/setup")
	}
	return desktopRedirect(w, "/desktop/authorize?"+params.Encode())
}

func (a *API) authorizeDesktop(w http.ResponseWriter, r *http.Request) error {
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
		return httpx.BadRequest("Invalid desktop login request.")
	}
	// ParseForm also collects the URL query. Only accept the posted fields.
	params, err := desktopParameters(r.PostForm)
	if err != nil {
		return err
	}
	if len(r.PostForm["userId"]) != 1 || !httpx.IsUUID(r.PostForm.Get("userId")) || len(r.PostForm["decision"]) != 1 {
		return httpx.BadRequest("Invalid desktop login request.")
	}
	switch r.PostForm.Get("decision") {
	case "deny":
		callback := url.Values{"error": {"access_denied"}, "state": params["state"]}
		return desktopRedirect(w, params.Get("redirect_uri")+"?"+callback.Encode())
	case "approve":
		// Only explicit approval can issue a code.
	default:
		return httpx.BadRequest("Invalid desktop login request.")
	}
	if a.identity.SetupRequired() {
		return desktopRedirect(w, "/setup")
	}
	viewer, err := a.sessions.Get(r)
	if err != nil {
		return err
	}
	// Another tab may have signed out or switched users since confirmation
	// was displayed. Show the current account before granting access.
	if viewer == nil || r.PostForm.Get("userId") != viewer.User.ID {
		return desktopRedirect(w, "/desktop/authorize?"+params.Encode())
	}
	if !viewer.User.Active() {
		return httpx.Forbidden()
	}

	code := auth.RandomToken(32)
	_, err = a.challenges.Insert(r.Context(), a.pool, webauthn.NewChallengeRow{
		Purpose:    desktopPurpose,
		UserID:     viewer.User.ID,
		Identifier: desktopCodeID(code, params.Get("redirect_uri")),
		Challenge:  params.Get("code_challenge"),
		Payload:    viewer.Session.ID,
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
	return desktopRedirect(w, params.Get("redirect_uri")+"?"+callback.Encode())
}

type exchangeDesktopCodeRequest struct {
	Code         string `json:"code"`
	CodeVerifier string `json:"codeVerifier"`
	RedirectURI  string `json:"redirectUri"`
	DeviceName   string `json:"deviceName"`
}

type desktopSession struct {
	SessionToken    string     `json:"sessionToken"`
	CookieExpiresAt httpx.Time `json:"cookieExpiresAt"`
}

func (a *API) exchangeDesktopCode(w http.ResponseWriter, r *http.Request) error {
	// Only the native HTTP client receives a bearer token. No browser
	// credentials or fetches, even from a trusted web origin.
	if r.Header.Get("Cookie") != "" || r.Header.Get("Origin") != "" || r.Header.Get("Sec-Fetch-Site") != "" || a.identity.SetupRequired() {
		return httpx.Forbidden()
	}
	var body exchangeDesktopCodeRequest
	if err := httpx.DecodeJSON(r, &body); err != nil {
		return err
	}
	v := httpx.NewValidator("request body")
	v.Check(desktopCallback(body.RedirectURI), "redirectUri", "Invalid loopback callback")
	v.Check(desktopDigest.MatchString(body.Code), "code", "Invalid desktop login code")
	v.Check(desktopVerifier.MatchString(body.CodeVerifier), "codeVerifier", "Invalid PKCE verifier")
	v.Check(utf8.RuneCountInString(body.DeviceName) <= 256, "deviceName", "Must be at most 256 characters")
	if err := v.Err(); err != nil {
		return err
	}

	// A single DELETE matches both hashes and the deadline. A wrong
	// verifier cannot redeem the code or invalidate the host's attempt.
	challenge, err := a.challenges.Consume(r.Context(), a.pool, webauthn.ChallengeMatch{
		Purpose:    desktopPurpose,
		Identifier: desktopCodeID(body.Code, body.RedirectURI),
		Challenge:  auth.HashToken(body.CodeVerifier),
	})
	if errors.Is(err, webauthn.ErrChallengeExpired) {
		return httpx.BadRequest("Invalid or expired code.")
	}
	if err != nil {
		return err
	}
	grant := auth.DesktopGrant{DeviceName: desktopDeviceName(body.DeviceName)}
	if challenge.UserID == nil || json.Unmarshal(challenge.Payload, &grant.BrowserSessionID) != nil || !httpx.IsUUID(grant.BrowserSessionID) {
		return httpx.BadRequest("Invalid or expired code.")
	}
	token, _, err := a.sessions.CreateDesktop(r.Context(), r, *challenge.UserID, grant)
	if errors.Is(err, auth.ErrInactiveAccount) {
		return httpx.Forbidden()
	}
	if err != nil {
		return err
	}
	w.Header().Set("Cache-Control", "private, no-store")
	return httpx.OK(w, desktopSession{
		SessionToken:    token,
		CookieExpiresAt: httpx.Time(time.Now().Add(auth.SessionCookieMaxAge)),
	})
}

// A host name is an optional display label. Drop control and bidi formatting
// characters, collapse whitespace and enforce the database's code point limit.
func desktopDeviceName(raw string) string {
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
