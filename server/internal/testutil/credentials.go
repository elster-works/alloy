package testutil

import (
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/elster-works/funkbild/server/internal/auth"
)

// APIToken mints a personal API token of userID with exactly perms. Unlike the
// real operation it does not need the account to hold them.
func APIToken(t testing.TB, pool *pgxpool.Pool, userID string, perms ...string) string {
	t.Helper()
	token := auth.APITokenPrefix + auth.RandomToken(32)
	Exec(t, pool, `insert into api_token (user_id, name, token_prefix, token_hash, permissions)
		values ($1, 'test', $2, $3, $4)`, userID, token[:len(auth.APITokenPrefix)+6], auth.HashToken(token), perms)
	return token
}

// WebSession starts a live browser session of userID and returns its id.
func WebSession(t testing.TB, pool *pgxpool.Pool, userID string) string {
	t.Helper()
	cookie := SessionCookie(t, pool, userID)
	return Value[string](t, pool, `select id::text from auth_session where token_hash = $1`, auth.HashToken(cookie.Value))
}

// DeviceToken inserts a live device session of userID granted exactly perms and
// returns its Bearer token.
func DeviceToken(t testing.TB, pool *pgxpool.Pool, userID string, perms ...string) string {
	t.Helper()
	token := auth.RandomToken(32)
	Exec(t, pool, `insert into auth_session (token_hash, user_id, expires_at, last_seen_at, client_kind, device_name, permissions)
		values ($1, $2, now() + interval '90 days', now(), 'device', 'test', $3)`, auth.HashToken(token), userID, perms)
	return token
}

// Native is a client that sends token as its Bearer credential and none of a
// browser's headers or cookies.
func (c *Client) Native(token string) *Client {
	native := c.NewBrowser()
	native.Header.Del("Sec-Fetch-Site")
	native.Header.Set("Authorization", "Bearer "+token)
	return native
}
