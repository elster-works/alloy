package authapi

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/zekurio/alloy/server/internal/auth"
	"github.com/zekurio/alloy/server/internal/httpx"
	"github.com/zekurio/alloy/server/internal/spectest"
	"github.com/zekurio/alloy/server/internal/testutil"
)

const (
	desktopAuthorize = "/api/v1/auth/desktop/authorize"
	desktopToken     = "/api/v1/auth/desktop/token"
	desktopForm      = "application/x-www-form-urlencoded"
	callbackURL      = "http://127.0.0.1:49153/callback"
)

func desktopRequest(verifier string) url.Values {
	return url.Values{
		"redirect_uri":          {callbackURL},
		"code_challenge":        {auth.HashToken(verifier)},
		"code_challenge_method": {"S256"},
		"state":                 {auth.RandomToken(32)},
	}
}

func desktopClient(f *fixture) *testutil.Client {
	c := *f.browser
	c.Header = http.Header{"User-Agent": {"Alloy-Desktop/0.1.3 (linux; x86_64)"}}
	return &c
}

func confirmDesktop(t *testing.T, browser *testutil.Client, params url.Values) string {
	t.Helper()
	params.Set("decision", "approve")
	res := spectest.Check(t, browser.Do("POST", desktopAuthorize, strings.NewReader(params.Encode()), "Content-Type", desktopForm).Expect(t, 302), "authorizeDesktop")
	callback, err := res.Location()
	if err != nil {
		t.Fatal(err)
	}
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

func TestDesktopSignIn(t *testing.T) {
	f := newFixture(t)
	user := f.user(testutil.UserOptions{})
	browser, native := f.signedIn(user.ID), desktopClient(f)
	verifier := auth.RandomToken(32)
	params := desktopRequest(verifier)
	target := "/desktop/authorize?" + params.Encode()
	start := f.call(browser, "startDesktopSignIn", "GET", desktopAuthorize+"?"+params.Encode(), nil).Expect(t, 302)
	if got := start.Header.Get("Location"); got != target {
		t.Fatalf("confirmation redirect: %s", got)
	}
	if n := f.count("select count(*) from auth_challenge"); n != 0 {
		t.Fatal("GET issued a code")
	}
	params.Set("locale", "de")
	params.Set("userId", user.ID)
	code := confirmDesktop(t, browser, params)
	if f.count(`select count(*) from auth_challenge where user_id=$1 and identifier=$2 and challenge=$3
		and expires_at > now() and expires_at <= now() + interval '2 minutes'`, user.ID, desktopCodeID(code, callbackURL), auth.HashToken(verifier)) != 1 {
		t.Fatal("expected a short-lived hashed challenge")
	}

	body := map[string]string{"code": code, "redirectUri": callbackURL, "codeVerifier": auth.RandomToken(32), "deviceName": "  My   PC\t🌻\u202e\x00  "}
	native.Do("POST", desktopToken, body).Expect(t, 400)
	body["codeVerifier"] = verifier
	for _, callback := range []string{"", "http://127.0.0.1:49154/callback", callbackURL + "?x=1"} {
		body["redirectUri"] = callback
		native.Do("POST", desktopToken, body).Expect(t, 400)
	}
	delete(body, "redirectUri")
	native.Do("POST", desktopToken, body).Expect(t, 400)
	body["redirectUri"] = callbackURL
	for _, header := range [][2]string{{"Origin", publicOrigin}, {"Sec-Fetch-Site", "same-origin"}, {"Cookie", "x=y"}} {
		native.Do("POST", desktopToken, body, header[0], header[1]).Expect(t, 403)
	}
	res := f.call(native, "exchangeDesktopCode", "POST", desktopToken, spectest.Request(t, "exchangeDesktopCode", body)).Expect(t, 200)
	var credentials struct {
		SessionToken    string
		CookieExpiresAt time.Time
	}
	res.JSON(t, &credentials)
	if len(res.Cookies()) != 0 || res.Header.Get("Cache-Control") != "private, no-store" ||
		len(credentials.SessionToken) != 43 || time.Until(credentials.CookieExpiresAt) < auth.SessionCookieMaxAge-time.Minute {
		t.Fatal("invalid desktop session response")
	}
	f.call(native, "exchangeDesktopCode", "POST", desktopToken, body).Expect(t, 400)
	desktop := f.browser.As(&http.Cookie{Name: auth.SessionCookie, Value: credentials.SessionToken, Path: "/"})
	sessionPath := "/api/v1/auth/session"
	var data struct {
		User    struct{ ID string }
		Session struct{ ID string }
	}
	f.call(desktop, "getSession", "GET", sessionPath, nil).Expect(t, 200).JSON(t, &data)
	if data.User.ID != user.ID || data.Session.ID == "" {
		t.Fatal("session cookie did not authenticate the desktop")
	}
	sessions, err := f.sessions.ListForUser(f.ctx, user.ID, data.Session.ID)
	if err != nil || len(sessions) != 2 || sessions[0].ClientKind != "desktop" ||
		sessions[0].DeviceName == nil || *sessions[0].DeviceName != "My PC 🌻" || sessions[1].ClientKind != "web" {
		t.Fatalf("session labels: %v %v", sessions, err)
	}
	browser.Do("DELETE", sessionPath, nil).Expect(t, 204)
	if strings.TrimSpace(string(desktop.Get(sessionPath).Expect(t, 200).Body)) == "null" {
		t.Fatal("browser sign-out also revoked the desktop")
	}
	if removed, err := f.sessions.DeleteForUser(f.ctx, user.ID, data.Session.ID); err != nil || !removed {
		t.Fatalf("desktop revocation: %v, %v", removed, err)
	}
	if got := strings.TrimSpace(string(desktop.Get(sessionPath).Expect(t, 200).Body)); got != "null" {
		t.Fatal("revoked desktop session was still valid")
	}
}

func TestDesktopDecline(t *testing.T) {
	f := newFixture(t)
	user := f.user(testutil.UserOptions{})
	browser := f.signedIn(user.ID)
	params := desktopRequest(auth.RandomToken(32))
	params.Set("userId", user.ID)
	submit := func() *testutil.Response {
		return browser.Do("POST", desktopAuthorize, strings.NewReader(params.Encode()), "Content-Type", desktopForm)
	}
	submit().Expect(t, 400)
	params.Set("decision", "unknown")
	submit().Expect(t, 400)
	params["decision"] = []string{"approve", "deny"}
	submit().Expect(t, 400)
	params.Set("decision", "deny")
	res := spectest.Check(t, submit().Expect(t, 302), "authorizeDesktop")
	if got := res.Header.Get("Location"); got != callbackURL+"?error=access_denied&state="+params.Get("state") {
		t.Errorf("decline redirect: %s", got)
	}
	params.Set("redirect_uri", "https://other.test/callback")
	if submit().Expect(t, 400).Header.Get("Location") != "" {
		t.Fatal("decline redirected to an unvalidated URL")
	}
	if f.count("select count(*) from auth_challenge") != 0 {
		t.Fatal("issued a code without approval")
	}
}

func TestDesktopRequiresActiveApproval(t *testing.T) {
	f := newFixture(t)
	user := f.user(testutil.UserOptions{})
	browser := f.signedIn(user.ID)
	params := desktopRequest(auth.RandomToken(32))
	confirm := func(c *testutil.Client) *testutil.Response {
		return c.Do("POST", desktopAuthorize, strings.NewReader(params.Encode()), "Content-Type", desktopForm)
	}
	target := "/desktop/authorize?" + params.Encode()
	params.Set("userId", user.ID)
	params.Set("decision", "approve")
	if confirm(f.browser).Expect(t, 302).Header.Get("Location") != target {
		t.Fatal("signed-out confirmation lost the login request")
	}
	params.Set("userId", httpx.NewUUID())
	if confirm(browser).Expect(t, 302).Header.Get("Location") != target {
		t.Fatal("account changed without fresh confirmation")
	}
	params.Set("userId", user.ID)
	f.suspend(user.ID)
	confirm(browser).Expect(t, 403)
	f.settings.set(func(s *fakeSettings) { s.setupComplete = false })
	if got := confirm(browser).Expect(t, 302).Header.Get("Location"); got != "/setup" {
		t.Errorf("setup: %s", got)
	}
	if got := browser.Get(desktopAuthorize+"?"+params.Encode()).Expect(t, 302).Header.Get("Location"); got != "/setup" {
		t.Errorf("setup: %s", got)
	}
	if f.count("select count(*) from auth_challenge") != 0 {
		t.Fatal("issued code without active approval")
	}
}

func TestDesktopExchangeRechecksGrant(t *testing.T) {
	f := newFixture(t)
	native := desktopClient(f)
	for _, change := range []string{"expired", "revoked", "suspended", "disabled", "deleted"} {
		user := f.user(testutil.UserOptions{})
		browser := f.signedIn(user.ID)
		verifier := auth.RandomToken(32)
		params := desktopRequest(verifier)
		params.Set("userId", user.ID)
		code := confirmDesktop(t, browser, params)
		status := 403
		switch change {
		case "expired":
			f.exec("update auth_challenge set expires_at=now() where user_id=$1", user.ID)
			status = 400
		case "revoked":
			browser.Do("DELETE", "/api/v1/auth/session", nil).Expect(t, 204)
		case "suspended":
			f.suspend(user.ID)
		case "disabled":
			f.selfDisable(user.ID)
		case "deleted":
			f.exec(`delete from "user" where id=$1`, user.ID)
			status = 400
		}
		f.call(native, "exchangeDesktopCode", "POST", desktopToken, map[string]string{"code": code, "redirectUri": callbackURL, "codeVerifier": verifier}).Expect(t, status)
	}
	if f.count("select count(*) from auth_session where client_kind='desktop'") != 0 {
		t.Fatal("signed in after invalidation")
	}
}

func TestDesktopRequestValidation(t *testing.T) {
	f := newFixture(t)
	browser := f.signedIn(f.user(testutil.UserOptions{}).ID)
	base := desktopRequest(auth.RandomToken(32))
	for _, invalid := range []string{
		"https://127.0.0.1:49153/callback", "http://localhost:49153/callback",
		"http://127.0.0.1:49153@other.test/callback", "http://other.test@127.0.0.1:49153/callback",
		"http://127.0.0.1:49153/other", "http://127.0.0.1:80/callback",
		"http://127.0.0.1:65536/callback", "http://127.0.0.1/callback",
		callbackURL + "?state=other", callbackURL + "#fragment", callbackURL + "\r\n",
	} {
		if desktopCallback(invalid) {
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
		spectest.Check(t, browser.Get(desktopAuthorize+"?"+raw).Expect(t, 400), "startDesktopSignIn")
		spectest.Check(t, browser.Do("POST", desktopAuthorize, strings.NewReader(raw), "Content-Type", desktopForm).Expect(t, 400), "authorizeDesktop")
	}
	if f.count("select count(*) from auth_challenge") != 0 {
		t.Fatal("invalid parameters issued a code")
	}
}

func TestDesktopFormAndTokenValidation(t *testing.T) {
	f := newFixture(t)
	browser := f.signedIn(f.user(testutil.UserOptions{}).ID)
	base := desktopRequest(auth.RandomToken(32))
	browser.Do("POST", desktopAuthorize, strings.NewReader(base.Encode()), "Content-Type", desktopForm).Expect(t, 400)
	browser.Do("POST", desktopAuthorize+"?"+base.Encode(), strings.NewReader(""), "Content-Type", desktopForm).Expect(t, 400)
	browser.Do("POST", desktopAuthorize, base).Expect(t, 415)
	browser.Do("POST", desktopAuthorize, strings.NewReader(base.Encode()+"&padding="+strings.Repeat("x", 4096)), "Content-Type", desktopForm).Expect(t, 413)
	native := desktopClient(f)
	for _, raw := range []string{"{}", `{"code":"x","codeVerifier":"x"}`, `{"code":4}`} {
		f.call(native, "exchangeDesktopCode", "POST", desktopToken, strings.NewReader(raw)).Expect(t, 400)
	}
	native.Do("POST", desktopToken, map[string]string{"code": strings.Repeat("x", 4096)}).Expect(t, 413)
	if f.count("select count(*) from auth_challenge") != 0 {
		t.Fatal("bad request issued a code")
	}
}

func TestDesktopSignInProtection(t *testing.T) {
	f := newFixture(t)
	site := testutil.Serve(t, httpx.CSRF([]string{publicOrigin}, f.handler))
	user := f.user(testutil.UserOptions{})
	browser := site.As(testutil.SessionCookie(t, f.pool, user.ID))
	params := desktopRequest(auth.RandomToken(32))
	params.Set("userId", user.ID)
	params.Set("decision", "approve")
	for _, source := range []string{"cross-site", "same-site", ""} {
		browser.Do("POST", desktopAuthorize, strings.NewReader(params.Encode()), "Content-Type", desktopForm, "Sec-Fetch-Site", source).Expect(t, 403)
	}
	if f.count("select count(*) from auth_challenge") != 0 {
		t.Fatal("cross-origin confirmation issued a code")
	}
	// A browser without Fetch Metadata can still submit a trusted Origin.
	browser.Do("POST", desktopAuthorize, strings.NewReader(params.Encode()), "Content-Type", desktopForm, "Sec-Fetch-Site", "", "Origin", publicOrigin).Expect(t, 302)
	if f.count("select count(*) from auth_challenge") != 1 {
		t.Fatal("trusted browser could not confirm the request")
	}
}

func TestDesktopRateLimits(t *testing.T) {
	f := newFixture(t)
	site := f.browser
	for range 10 {
		site.Do("POST", desktopAuthorize, nil).Expect(t, 415)
	}
	expectCode(t, site.Do("POST", desktopAuthorize, nil), 429, "rate_limited")
	for range 30 {
		site.Do("POST", desktopToken, nil).Expect(t, 403)
	}
	expectCode(t, site.Do("POST", desktopToken, nil), 429, "rate_limited")
}

func TestDesktopConcurrentExchange(t *testing.T) {
	f := newFixture(t)
	user := f.user(testutil.UserOptions{})
	browser := f.signedIn(user.ID)
	verifier := auth.RandomToken(32)
	params := desktopRequest(verifier)
	params.Set("userId", user.ID)
	code := confirmDesktop(t, browser, params)
	native := desktopClient(f)
	body, err := json.Marshal(map[string]string{"code": code, "redirectUri": callbackURL, "codeVerifier": verifier})
	if err != nil {
		t.Fatal(err)
	}
	start := make(chan struct{})
	var wg sync.WaitGroup
	var statuses [2]int
	for i := range statuses {
		wg.Go(func() {
			<-start
			res, err := native.HTTP.Post(native.BaseURL+desktopToken, "application/json", bytes.NewReader(body))
			if err != nil {
				t.Error(err)
				return
			}
			defer res.Body.Close()
			statuses[i] = res.StatusCode
		})
	}
	close(start)
	wg.Wait()
	a, b := statuses[0], statuses[1]
	if min(a, b) != 200 || max(a, b) != 400 || f.count("select count(*) from auth_session where client_kind='desktop'") != 1 {
		t.Errorf("concurrent responses %d and %d, want one desktop session", a, b)
	}
}
