package auth_test

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/elster-works/funkbild/server/internal/auth"
	"github.com/elster-works/funkbild/server/internal/httpx"
	"github.com/elster-works/funkbild/server/internal/testutil"
)

func TestSessionsAndMiddleware(t *testing.T) {
	pool := testutil.DB(t)
	sessions := testutil.Sessions(pool)
	gate := false

	r := httpx.NewRouter("/api/v1")
	whoami := func(w http.ResponseWriter, r *http.Request) error {
		return httpx.OK(w, map[string]string{"id": auth.ViewerID(r)})
	}
	r.Handle("active", "GET", "/active", whoami, httpx.Use(sessions.RequireActive()))
	r.Handle("any", "GET", "/any", whoami, httpx.Use(sessions.RequireWebAny()))
	r.Handle("admin", "GET", "/admin", whoami, httpx.Use(sessions.RequirePerm(auth.PermInstanceManage)))
	r.Handle("browse", "GET", "/browse", func(w http.ResponseWriter, r *http.Request) error {
		id, err := sessions.ReadViewerID(r)
		if err != nil {
			return err
		}
		return httpx.OK(w, map[string]string{"id": id})
	}, httpx.Use(sessions.BrowseGate(func() bool { return gate })))
	r.Handle("signIn", "POST", "/sign-in/{userId}", func(w http.ResponseWriter, r *http.Request) error {
		token, _, err := sessions.Create(r.Context(), r, r.PathValue("userId"))
		if err == auth.ErrInactiveAccount {
			return httpx.Forbidden()
		}
		if err != nil {
			return err
		}
		sessions.Cookies().SetSession(w, token)
		return httpx.NoContent(w)
	})
	anon := testutil.Serve(t, sessions.Attach(r))

	user := testutil.CreateUser(t, pool, testutil.UserOptions{})
	admin := testutil.CreateUser(t, pool, testutil.UserOptions{Role: "admin"})
	disabled := testutil.CreateUser(t, pool, testutil.UserOptions{Status: "disabled"})

	asUser := anon.NewBrowser(testutil.SessionCookie(t, pool, user.ID))
	asAdmin := anon.NewBrowser(testutil.SessionCookie(t, pool, admin.ID))
	asDisabled := anon.NewBrowser(testutil.SessionCookie(t, pool, disabled.ID))

	checks := []struct {
		name   string
		client *testutil.Client
		path   string
		status int
	}{
		{"anon active", anon, "/api/v1/active", 401},
		{"user active", asUser, "/api/v1/active", 200},
		{"disabled active", asDisabled, "/api/v1/active", 403},
		{"disabled any", asDisabled, "/api/v1/any", 200},
		{"user admin", asUser, "/api/v1/admin", 403},
		{"admin admin", asAdmin, "/api/v1/admin", 200},
		{"anon admin", anon, "/api/v1/admin", 401},
		{"anon browse open", anon, "/api/v1/browse", 200},
	}
	for _, check := range checks {
		res := check.client.Get(check.path)
		if res.StatusCode != check.status {
			t.Errorf("%s: status %d, want %d (%s)", check.name, res.StatusCode, check.status, res.Body)
		}
	}

	gate = true
	anon.Get("/api/v1/browse").Expect(t, 401)
	asDisabled.Get("/api/v1/browse").Expect(t, 401)
	asUser.Get("/api/v1/browse").Expect(t, 200)

	// Sign in through the store, then use the cookie it set.
	browser := testutil.Serve(t, sessions.Attach(r))
	res := browser.Do("POST", "/api/v1/sign-in/"+user.ID, nil).Expect(t, 204)
	token := res.Cookie(auth.SessionCookie)
	if token == nil || token.Value == "" {
		t.Fatal("sign-in issued no session cookie")
	}
	sum := sha256.Sum256([]byte(token.Value))
	if !testutil.Value[bool](t, pool, `select exists(select 1 from auth_session where user_id = $1 and token_hash = $2)`, user.ID, base64.RawURLEncoding.EncodeToString(sum[:])) {
		t.Fatal("missing session with the cookie's SHA-256 digest")
	}
	var who struct{ ID string }
	browser.Get("/api/v1/active").Expect(t, 200).JSON(t, &who)
	if who.ID != user.ID {
		t.Errorf("signed in as %q, want %q", who.ID, user.ID)
	}
	browser.Do("POST", "/api/v1/sign-in/"+disabled.ID, nil).Expect(t, 403)

	ctx := context.Background()
	list, err := sessions.ListForUser(ctx, user.ID, "00000000-0000-0000-0000-000000000000")
	if err != nil || len(list) != 2 {
		t.Fatalf("list sessions: %v, %d", err, len(list))
	}
	revoked, err := sessions.DeleteOthers(ctx, user.ID, list[0].ID)
	if err != nil || revoked != 1 {
		t.Fatalf("delete others: %v, %d", err, revoked)
	}
	if !testutil.Value[bool](t, pool, `select exists(select 1 from auth_session where id = $1)`, list[0].ID) {
		t.Fatal("DeleteOthers ended the kept session")
	}
}

// A header holds any byte from 0x80 up, so a browser's name need not be UTF-8.
func TestSessionStoresAnyUserAgent(t *testing.T) {
	pool := testutil.DB(t)
	sessions := testutil.Sessions(pool)
	user := testutil.CreateUser(t, pool, testutil.UserOptions{})
	r := httptest.NewRequest("POST", "/", nil)
	r.Header.Set("User-Agent", "K\xfcche/1 "+strings.Repeat("ü", 600))
	_, data, err := sessions.Create(t.Context(), r, user.ID)
	testutil.NoError(t, err)
	want := "K\uFFFDche/1 " + strings.Repeat("ü", 512-8)
	if got := testutil.Value[string](t, pool, `select user_agent from auth_session where id = $1`, data.Session.ID); got != want {
		t.Fatalf("user agent %q", got)
	}
}
