package authapi

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/zekurio/alloy/server/internal/auth"
	"github.com/zekurio/alloy/server/internal/httpx"
	"github.com/zekurio/alloy/server/internal/identity/identitytest"
	"github.com/zekurio/alloy/server/internal/spectest"
	"github.com/zekurio/alloy/server/internal/testutil"
)

const (
	deviceAuthorize = "/api/v1/auth/device/authorize"
	deviceToken     = "/api/v1/auth/device/token"
	deviceForm      = "application/x-www-form-urlencoded"
	callbackURL     = "http://127.0.0.1:49153/callback"
)

func deviceRequest(verifier string) url.Values {
	return url.Values{
		"redirect_uri":          {callbackURL},
		"code_challenge":        {auth.HashToken(verifier)},
		"code_challenge_method": {"S256"},
		"state":                 {auth.RandomToken(32)},
	}
}

func nativeClient(f *fixture) *testutil.Client {
	c := *f.Client
	c.Header = http.Header{"User-Agent": {"TestClient/0.1.3 (linux; x86_64)"}}
	return &c
}

func confirmDevice(t *testing.T, browser *testutil.Client, params url.Values) string {
	t.Helper()
	params.Set("decision", "approve")
	res := spectest.Check(t, browser.Do("POST", deviceAuthorize, strings.NewReader(params.Encode()), "Content-Type", deviceForm).Expect(t, 302), "authorizeDevice")
	callback, err := res.Location()
	testutil.NoError(t, err)
	values := callback.Query()
	callback.RawQuery = ""
	if callback.String() != callbackURL || values.Get("state") != params.Get("state") ||
		values.Get("code") == "" || len(values) != 3 || values.Get("locale") == "" {
		t.Fatalf("invalid callback: %s", res.Header.Get("Location"))
	}
	if params.Get("locale") == "de" && values.Get("locale") != "de" {
		t.Error("did not preserve locale")
	}
	if res.Header.Get("Cache-Control") != "private, no-store" || res.Header.Get("Referrer-Policy") != "no-referrer" {
		t.Errorf("unsafe callback headers: %v", res.Header)
	}
	return values.Get("code")
}

func TestDeviceSignIn(t *testing.T) {
	f := newFixture(t)
	user := f.user(testutil.UserOptions{})
	browser, native := f.SignedIn(user.ID), nativeClient(f)
	verifier := auth.RandomToken(32)
	params := deviceRequest(verifier)
	target := "/device/authorize?" + params.Encode()
	start := f.call(browser, "startDeviceSignIn", "GET", deviceAuthorize+"?"+params.Encode(), nil).Expect(t, 302)
	if got := start.Header.Get("Location"); got != target {
		t.Fatalf("confirmation redirect: %s", got)
	}
	if n := f.Count("select count(*) from auth_challenge"); n != 0 {
		t.Fatal("GET issued a code")
	}
	params.Set("locale", "de")
	params.Set("userId", user.ID)
	code := confirmDevice(t, browser, params)
	if f.Count(`select count(*) from auth_challenge where user_id=$1 and identifier=$2 and challenge=$3
		and expires_at > now() and expires_at <= now() + interval '2 minutes'`, user.ID, deviceCodeID(code, callbackURL), auth.HashToken(verifier)) != 1 {
		t.Fatal("expected a short-lived hashed challenge")
	}

	body := map[string]string{"code": code, "redirectUri": callbackURL, "codeVerifier": auth.RandomToken(32), "deviceName": "  My   PC\t🌻\u202e\x00  "}
	native.Do("POST", deviceToken, body).Expect(t, 400)
	body["codeVerifier"] = verifier
	for _, callback := range []string{"", "http://127.0.0.1:49154/callback", callbackURL + "?x=1"} {
		body["redirectUri"] = callback
		native.Do("POST", deviceToken, body).Expect(t, 400)
	}
	delete(body, "redirectUri")
	native.Do("POST", deviceToken, body).Expect(t, 400)
	body["redirectUri"] = callbackURL
	for _, header := range [][2]string{{"Origin", publicOrigin}, {"Sec-Fetch-Site", "same-origin"}, {"Cookie", "x=y"}} {
		native.Do("POST", deviceToken, body, header[0], header[1]).Expect(t, 403)
	}
	res := f.call(native, "exchangeDeviceCode", "POST", deviceToken, spectest.Request(t, "exchangeDeviceCode", body)).Expect(t, 200)
	var credentials deviceSession
	res.JSON(t, &credentials)
	if len(res.Cookies()) != 0 || res.Header.Get("Cache-Control") != "private, no-store" ||
		len(credentials.SessionToken) != 43 {
		t.Fatal("invalid device session response")
	}
	f.call(native, "exchangeDeviceCode", "POST", deviceToken, body).Expect(t, 400)
	device := nativeClient(f)
	device.Header.Set("Authorization", "Bearer "+credentials.SessionToken)
	sessionPath := "/api/v1/auth/session"
	var data struct {
		User    struct{ ID string }
		Session struct{ ID string }
	}
	f.call(device, "getSession", "GET", sessionPath, nil).Expect(t, 200).JSON(t, &data)
	if data.User.ID != user.ID || data.Session.ID == "" {
		t.Fatal("bearer token did not authenticate the device")
	}
	sessions, err := f.sessions.ListForUser(f.ctx, user.ID, data.Session.ID)
	if err != nil || len(sessions) != 2 || sessions[0].ClientKind != "device" ||
		sessions[0].DeviceName == nil || *sessions[0].DeviceName != "My PC 🌻" || sessions[1].ClientKind != "web" {
		t.Fatalf("session labels: %v %v", sessions, err)
	}
	browser.Do("DELETE", sessionPath, nil).Expect(t, 204)
	if strings.TrimSpace(string(device.Get(sessionPath).Expect(t, 200).Body)) == "null" {
		t.Fatal("browser sign-out also revoked the device")
	}
	if removed, err := f.sessions.DeleteForUser(f.ctx, user.ID, data.Session.ID); err != nil || !removed {
		t.Fatalf("device revocation: %v, %v", removed, err)
	}
	if got := strings.TrimSpace(string(device.Get(sessionPath).Expect(t, 200).Body)); got != "null" {
		t.Fatal("revoked device session was still valid")
	}

	// IPv6 loopback callbacks are accepted alongside 127.0.0.1.
	ipv6Params := deviceRequest(auth.RandomToken(32))
	ipv6Params.Set("redirect_uri", "http://[::1]:49153/callback")
	f.call(browser, "startDeviceSignIn", "GET", deviceAuthorize+"?"+ipv6Params.Encode(), nil).Expect(t, 302)
}

func TestDeviceDecline(t *testing.T) {
	f := newFixture(t)
	user := f.user(testutil.UserOptions{})
	browser := f.SignedIn(user.ID)
	params := deviceRequest(auth.RandomToken(32))
	params.Set("userId", user.ID)
	submit := func() *testutil.Response {
		return browser.Do("POST", deviceAuthorize, strings.NewReader(params.Encode()), "Content-Type", deviceForm)
	}
	submit().Expect(t, 400)
	params.Set("decision", "unknown")
	submit().Expect(t, 400)
	params["decision"] = []string{"approve", "deny"}
	submit().Expect(t, 400)
	params.Set("decision", "deny")
	res := spectest.Check(t, submit().Expect(t, 302), "authorizeDevice")
	if got := res.Header.Get("Location"); got != callbackURL+"?error=access_denied&state="+params.Get("state") {
		t.Errorf("decline redirect: %s", got)
	}
	params.Set("redirect_uri", "https://other.test/callback")
	if submit().Expect(t, 400).Header.Get("Location") != "" {
		t.Fatal("decline redirected to an unvalidated URL")
	}
	if f.Count("select count(*) from auth_challenge") != 0 {
		t.Fatal("issued a code without approval")
	}
}

func TestDeviceRequiresActiveApproval(t *testing.T) {
	f := newFixture(t)
	user := f.user(testutil.UserOptions{})
	browser := f.SignedIn(user.ID)
	params := deviceRequest(auth.RandomToken(32))
	confirm := func(c *testutil.Client) *testutil.Response {
		return c.Do("POST", deviceAuthorize, strings.NewReader(params.Encode()), "Content-Type", deviceForm)
	}
	target := "/device/authorize?" + params.Encode()
	params.Set("userId", user.ID)
	params.Set("decision", "approve")
	if confirm(f.Client).Expect(t, 302).Header.Get("Location") != target {
		t.Fatal("signed-out confirmation lost the login request")
	}
	params.Set("userId", httpx.NewUUID())
	if confirm(browser).Expect(t, 302).Header.Get("Location") != target {
		t.Fatal("account changed without fresh confirmation")
	}
	params.Set("userId", user.ID)
	f.suspend(user.ID)
	confirm(browser).Expect(t, 403)
	f.settings.Update(func(s *identitytest.Values) { s.SetupComplete = false })
	if got := confirm(browser).Expect(t, 302).Header.Get("Location"); got != "/setup" {
		t.Errorf("setup: %s", got)
	}
	if got := browser.Get(deviceAuthorize+"?"+params.Encode()).Expect(t, 302).Header.Get("Location"); got != "/setup" {
		t.Errorf("setup: %s", got)
	}
	if f.Count("select count(*) from auth_challenge") != 0 {
		t.Fatal("issued code without active approval")
	}
}

func TestDeviceExchangeRechecksGrant(t *testing.T) {
	f := newFixture(t)
	native := nativeClient(f)
	for _, change := range []string{"expired", "revoked", "suspended", "disabled", "deleted"} {
		user := f.user(testutil.UserOptions{})
		browser := f.SignedIn(user.ID)
		verifier := auth.RandomToken(32)
		params := deviceRequest(verifier)
		params.Set("userId", user.ID)
		code := confirmDevice(t, browser, params)
		status := 403
		switch change {
		case "expired":
			f.Exec("update auth_challenge set expires_at=now() where user_id=$1", user.ID)
			status = 400
		case "revoked":
			browser.Do("DELETE", "/api/v1/auth/session", nil).Expect(t, 204)
		case "suspended":
			f.suspend(user.ID)
		case "disabled":
			f.selfDisable(user.ID)
		case "deleted":
			f.Exec(`delete from "user" where id=$1`, user.ID)
			status = 400
		}
		f.call(native, "exchangeDeviceCode", "POST", deviceToken, map[string]string{"code": code, "redirectUri": callbackURL, "codeVerifier": verifier}).Expect(t, status)
	}
	if f.Count("select count(*) from auth_session where client_kind='device'") != 0 {
		t.Fatal("signed in after invalidation")
	}
}

func TestDeviceRequestValidation(t *testing.T) {
	f := newFixture(t)
	browser := f.SignedIn(f.user(testutil.UserOptions{}).ID)
	base := deviceRequest(auth.RandomToken(32))
	for _, invalid := range []string{
		"https://127.0.0.1:49153/callback", "http://localhost:49153/callback",
		"http://127.0.0.1:49153@other.test/callback", "http://other.test@127.0.0.1:49153/callback",
		"http://127.0.0.1:49153/other", "http://127.0.0.1:80/callback",
		"http://127.0.0.1:65536/callback", "http://127.0.0.1/callback",
		callbackURL + "?state=other", callbackURL + "#fragment", callbackURL + "\r\n",
	} {
		if deviceCallback(invalid) {
			t.Errorf("accepted callback %q", invalid)
		}
	}
	params, _ := url.ParseQuery(base.Encode())
	params.Set("redirect_uri", "http://other.test:49153/callback")
	for _, raw := range []string{
		strings.Replace(base.Encode(), "code_challenge_method=S256", "code_challenge_method=plain", 1),
		strings.Replace(base.Encode(), "code_challenge_method=S256", "", 1),
		base.Encode() + "&code_challenge_method=S256",
		params.Encode(), base.Encode() + "&state=duplicate", base.Encode() + "&code_challenge=x",
		base.Encode() + "&redirect_uri=" + url.QueryEscape(callbackURL), "bad=%", "state=short",
	} {
		spectest.Check(t, browser.Get(deviceAuthorize+"?"+raw).Expect(t, 400), "startDeviceSignIn")
		spectest.Check(t, browser.Do("POST", deviceAuthorize, strings.NewReader(raw), "Content-Type", deviceForm).Expect(t, 400), "authorizeDevice")
	}
	if f.Count("select count(*) from auth_challenge") != 0 {
		t.Fatal("invalid parameters issued a code")
	}
}

func TestDeviceFormAndTokenValidation(t *testing.T) {
	f := newFixture(t)
	browser := f.SignedIn(f.user(testutil.UserOptions{}).ID)
	base := deviceRequest(auth.RandomToken(32))
	browser.Do("POST", deviceAuthorize, strings.NewReader(base.Encode()), "Content-Type", deviceForm).Expect(t, 400)
	browser.Do("POST", deviceAuthorize+"?"+base.Encode(), strings.NewReader(""), "Content-Type", deviceForm).Expect(t, 400)
	browser.Do("POST", deviceAuthorize, base).Expect(t, 415)
	browser.Do("POST", deviceAuthorize, strings.NewReader(base.Encode()+"&padding="+strings.Repeat("x", 4096)), "Content-Type", deviceForm).Expect(t, 413)
	native := nativeClient(f)
	for _, raw := range []string{"{}", `{"code":"x","codeVerifier":"x"}`, `{"code":4}`} {
		f.call(native, "exchangeDeviceCode", "POST", deviceToken, strings.NewReader(raw)).Expect(t, 400)
	}
	native.Do("POST", deviceToken, map[string]string{"code": strings.Repeat("x", 4096)}).Expect(t, 413)
	if f.Count("select count(*) from auth_challenge") != 0 {
		t.Fatal("bad request issued a code")
	}
}

func TestDeviceSignInProtection(t *testing.T) {
	f := newFixture(t)
	site := testutil.Serve(t, httpx.CSRF([]string{publicOrigin}, f.Handler))
	user := f.user(testutil.UserOptions{})
	browser := site.NewBrowser(testutil.SessionCookie(t, f.Pool, user.ID))
	params := deviceRequest(auth.RandomToken(32))
	params.Set("userId", user.ID)
	params.Set("decision", "approve")
	for _, source := range []string{"cross-site", "same-site", ""} {
		browser.Do("POST", deviceAuthorize, strings.NewReader(params.Encode()), "Content-Type", deviceForm, "Sec-Fetch-Site", source).Expect(t, 403)
	}
	if f.Count("select count(*) from auth_challenge") != 0 {
		t.Fatal("cross-origin confirmation issued a code")
	}
	// A browser without Fetch Metadata can still submit a trusted Origin.
	browser.Do("POST", deviceAuthorize, strings.NewReader(params.Encode()), "Content-Type", deviceForm, "Sec-Fetch-Site", "", "Origin", publicOrigin).Expect(t, 302)
	if f.Count("select count(*) from auth_challenge") != 1 {
		t.Fatal("trusted browser could not confirm the request")
	}
}

func TestDeviceRateLimits(t *testing.T) {
	f := newFixture(t)
	site := f.Client
	for range 10 {
		site.Do("POST", deviceAuthorize, nil).Expect(t, 415)
	}
	site.Do("POST", deviceAuthorize, nil).ExpectError(t, 429, "rate_limited")
	for range 30 {
		site.Do("POST", deviceToken, nil).Expect(t, 403)
	}
	site.Do("POST", deviceToken, nil).ExpectError(t, 429, "rate_limited")
}

func TestDeviceConcurrentExchange(t *testing.T) {
	f := newFixture(t)
	user := f.user(testutil.UserOptions{})
	browser := f.SignedIn(user.ID)
	verifier := auth.RandomToken(32)
	params := deviceRequest(verifier)
	params.Set("userId", user.ID)
	code := confirmDevice(t, browser, params)
	native := nativeClient(f)
	body := map[string]string{"code": code, "redirectUri": callbackURL, "codeVerifier": verifier}
	results := testutil.ConcurrentRequests(t, 2, func(int) (*testutil.Response, error) {
		return native.Request("POST", deviceToken, body)
	})
	a, b := results[0].StatusCode, results[1].StatusCode
	if min(a, b) != 200 || max(a, b) != 400 || f.Count("select count(*) from auth_session where client_kind='device'") != 1 {
		t.Errorf("concurrent responses %d and %d, want one device session", a, b)
	}
}

func TestDeviceUploadDraftScope(t *testing.T) {
	f := newFixture(t)
	user := f.user(testutil.UserOptions{})
	browser, native := f.SignedIn(user.ID), nativeClient(f)
	verifier := auth.RandomToken(32)
	params := deviceRequest(verifier)
	params.Set("scope", "invalid")
	browser.Get(deviceAuthorize+"?"+params.Encode()).Expect(t, 400)

	params.Set("scope", auth.ScopeUploadDraft)
	start := f.call(browser, "startDeviceSignIn", "GET", deviceAuthorize+"?"+params.Encode(), nil).Expect(t, 302)
	if got := start.Header.Get("Location"); got != "/device/authorize?"+params.Encode() {
		t.Fatalf("confirmation redirect: %s", got)
	}
	params.Set("userId", user.ID)
	code := confirmDevice(t, browser, params)

	res := f.call(native, "exchangeDeviceCode", "POST", deviceToken, spectest.Request(t, "exchangeDeviceCode", map[string]string{
		"code":         code,
		"redirectUri":  callbackURL,
		"codeVerifier": verifier,
		"deviceName":   "Rune tray",
	})).Expect(t, 200)
	var credentials deviceSession
	res.JSON(t, &credentials)
	if credentials.Scope != auth.ScopeUploadDraft || len(credentials.SessionToken) != 43 || time.Until(time.Time(credentials.ExpiresAt)) < 89*24*time.Hour {
		t.Fatalf("unexpected credentials: %+v", credentials)
	}

	device := nativeClient(f)
	device.Header.Set("Authorization", "Bearer "+credentials.SessionToken)
	// Scoped upload_draft tokens are rejected by full-scope routes like getSession.
	if got := strings.TrimSpace(string(device.Get("/api/v1/auth/session").Expect(t, 200).Body)); got != "null" {
		t.Fatalf("upload_draft token authenticated getSession: %s", got)
	}
	// Device status route returns metadata and account info.
	var status deviceSessionStatus
	f.call(device, "getDeviceSession", "GET", "/api/v1/auth/device/session", nil).Expect(t, 200).JSON(t, &status)
	if status.Scope != auth.ScopeUploadDraft || status.User.ID != user.ID || status.DeviceName == nil || *status.DeviceName != "Rune tray" {
		t.Fatalf("unexpected status: %+v", status)
	}
	// Web cookie cannot access device-only status endpoint.
	f.call(browser, "getDeviceSession", "GET", "/api/v1/auth/device/session", nil).Expect(t, 401)
	// Self-revocation ends the device token immediately.
	f.call(device, "revokeCurrentDeviceSession", "DELETE", "/api/v1/auth/device/session", nil).Expect(t, 204)
	f.call(device, "getDeviceSession", "GET", "/api/v1/auth/device/session", nil).Expect(t, 401)
}
