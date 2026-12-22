package testutil

import (
	"net/http"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/elster-works/funkbild/server/internal/auth"
)

// Site pairs an API test server with the database its routes use.
// The initial client and every new browser have separate cookie jars.
type Site struct {
	Pool    *pgxpool.Pool
	Handler http.Handler
	*Client
}

func ServeSite(t testing.TB, pool *pgxpool.Pool, handler http.Handler) Site {
	t.Helper()
	return Site{Pool: pool, Handler: handler, Client: Serve(t, handler)}
}

func (s Site) Exec(sql string, args ...any) {
	s.T.Helper()
	Exec(s.T, s.Pool, sql, args...)
}

func (s Site) Count(sql string, args ...any) int {
	s.T.Helper()
	return Value[int](s.T, s.Pool, sql, args...)
}

func (s Site) SignedIn(userID string) *Client {
	s.T.Helper()
	return s.NewBrowser(SessionCookie(s.T, s.Pool, userID))
}

// NewUser creates an account and a browser signed in as that user.
func (s Site) NewUser(opts UserOptions) (auth.User, *Client) {
	s.T.Helper()
	user := CreateUser(s.T, s.Pool, opts)
	return user, s.SignedIn(user.ID)
}
