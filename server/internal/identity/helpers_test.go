package identity

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/zekurio/alloy/server/internal/auth"
	"github.com/zekurio/alloy/server/internal/config"
	"github.com/zekurio/alloy/server/internal/httpx"
	"github.com/zekurio/alloy/server/internal/identity/identitytest"
	"github.com/zekurio/alloy/server/internal/testutil"
)

type fixture struct {
	t        *testing.T
	pool     *pgxpool.Pool
	settings *identitytest.Settings
	svc      *Service
	ctx      context.Context
	// avatars records SyncAvatar calls.
	avatarsMu sync.Mutex
	avatars   []string
	// disabledChanges counts OnDisabledChange calls.
	disabledChanges atomic.Int32
}

// newFixture builds a service on a fresh database: setup complete,
// passkeys on, registrations closed, OIDC off.
func newFixture(t *testing.T) *fixture {
	t.Helper()
	pool := testutil.DB(t)
	settings := identitytest.NewSettings(pool)
	settings.Update(func(s *identitytest.Values) {
		s.OIDC.AllowSignUp = true
		s.OIDC.GroupsClaim = "alloy_groups"
		s.Appearance.LoginSplash = config.LoginSplash{BlurPx: 24, DarkenOpacity: 0.8}
	})
	f := &fixture{t: t, pool: pool, settings: settings, ctx: context.Background()}
	f.svc = New(Options{
		Pool:            pool,
		Settings:        settings,
		Sessions:        testutil.Sessions(pool),
		PublicServerURL: "http://localhost:2552",
		Production:      true,
		SetupToken:      "0123456789abcdef0123456789abcdef",
		SyncAvatar: func(_ context.Context, userID, avatarURL string) {
			f.avatarsMu.Lock()
			defer f.avatarsMu.Unlock()
			f.avatars = append(f.avatars, userID+" "+avatarURL)
		},
		OnDisabledChange: func() { f.disabledChanges.Add(1) },
	})
	return f
}

func (f *fixture) user(opts testutil.UserOptions) auth.User {
	f.t.Helper()
	return testutil.CreateUser(f.t, f.pool, opts)
}

func (f *fixture) passkey(userID string) Passkey {
	f.t.Helper()
	p, err := f.svc.AddPasskey(f.ctx, userID, identitytest.Credential(f.t), nil)
	if err != nil {
		f.t.Fatalf("add passkey: %v", err)
	}
	return p
}

func (f *fixture) link(userID, providerAccountID string) {
	f.t.Helper()
	identitytest.Link(f.t, f.pool, userID, providerAccountID)
}

func request() *http.Request {
	r := httptest.NewRequest(http.MethodPost, "/api/v1/auth/passkey/sign-in/verify", nil)
	r.Header.Set("User-Agent", "Mozilla/5.0 (X11; Linux x86_64) Gecko/20100101 Firefox/140.0")
	return r
}

// errCode returns the API error code of err, "" for nil, or "<non-api>".
func errCode(err error) string {
	if err == nil {
		return ""
	}
	if apiErr, ok := httpx.AsError(err); ok {
		return apiErr.Code
	}
	return "<non-api: " + err.Error() + ">"
}

// expectOneWinner races two operations and returns the winner's index.
// The other must fail with exactly the specified API error.
func expectOneWinner(t *testing.T, rejection string, attempt func(int) error) int {
	t.Helper()
	errs := testutil.Concurrent(2, attempt)
	for i, err := range errs {
		if err == nil && errCode(errs[1-i]) == rejection {
			return i
		}
	}
	t.Fatalf("concurrent outcomes %v, want one success and one %s", errs, rejection)
	return -1
}

func expectCode(t *testing.T, what string, err error, code string) {
	t.Helper()
	if got := errCode(err); got != code {
		t.Fatalf("%s: error code %q, want %q (err: %v)", what, got, code, err)
	}
}

func (f *fixture) advance(d time.Duration) {
	base := f.svc.now()
	f.svc.now = func() time.Time { return base.Add(d) }
}

func named(username string) testutil.UserOptions { return testutil.UserOptions{Username: username} }

var timeNow = time.Now
