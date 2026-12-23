package auth_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/elster-works/funkbild/server/internal/auth"
	"github.com/elster-works/funkbild/server/internal/testutil"
)

// A request that read its credential just before a revocation must neither go
// on with it nor leave it in the cache for later requests.
func TestRevocationWhileRequestIsRead(t *testing.T) {
	ctx := context.Background()
	pool := testutil.DB(t)
	user := testutil.CreateUser(t, pool, testutil.UserOptions{})
	web := testutil.SessionCookie(t, pool, user.ID)
	token := testutil.APIToken(t, pool, user.ID, auth.PermClipsRead)
	for name, tc := range map[string]struct {
		authorize func(*http.Request)
		table     string
	}{
		"session":   {func(r *http.Request) { r.AddCookie(web) }, "auth_session"},
		"API token": {func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+token) }, "api_token"},
	} {
		t.Run(name, func(t *testing.T) {
			sessions := testutil.Sessions(pool)
			sessions.EnableCache(time.Minute, 10)
			// Old enough that the request also records when it was used.
			testutil.Exec(t, pool, `update auth_session set last_seen_at = now() - interval '2 hours'`)
			r := httptest.NewRequest("GET", "/", nil)
			tc.authorize(r)

			tx, err := pool.Begin(ctx)
			testutil.NoError(t, err)
			defer tx.Rollback(ctx)
			_, err = tx.Exec(ctx, `delete from `+tc.table)
			testutil.NoError(t, err)
			got := make(chan *auth.SessionData, 1)
			go func() {
				data, err := sessions.Get(r)
				if err != nil {
					t.Error(err)
				}
				got <- data
			}()
			testutil.Eventually(t, 10*time.Second, "the request to wait for the revocation", func() (bool, string) {
				return testutil.Value[bool](t, pool, `select exists (select 1 from pg_stat_activity
					where datname = current_database() and wait_event_type = 'Lock')`), ""
			})
			testutil.NoError(t, tx.Commit(ctx))
			sessions.InvalidateUser(user.ID)
			if data := <-got; data != nil {
				t.Error("the running request kept the revoked credential")
			}
			if data, err := sessions.Get(r); err != nil || data != nil {
				t.Errorf("a later request got %v, %v", data, err)
			}
		})
	}
}

// Signing out everywhere else also ends a device session that one of the other
// sessions is just approving.
func TestDeleteOthersSeesARunningDeviceSignIn(t *testing.T) {
	ctx := context.Background()
	pool := testutil.DB(t)
	sessions := testutil.Sessions(pool)
	user := testutil.CreateUser(t, pool, testutil.UserOptions{})
	keep, other := testutil.WebSession(t, pool, user.ID), testutil.WebSession(t, pool, user.ID)

	// What CreateDevice does up to its commit.
	tx, err := pool.Begin(ctx)
	testutil.NoError(t, err)
	defer tx.Rollback(ctx)
	_, err = tx.Exec(ctx, `select id from "user" where id = $1 for update`, user.ID)
	testutil.NoError(t, err)
	testutil.NoError(t, auth.HoldWebSession(ctx, tx, user.ID, other))
	_, err = tx.Exec(ctx, `insert into auth_session (token_hash, user_id, client_kind, permissions, expires_at)
		values ('device', $1, 'device', '{clips:read}', now() + interval '1 day')`, user.ID)
	testutil.NoError(t, err)

	revoked := make(chan int, 1)
	go func() {
		n, err := sessions.DeleteOthers(ctx, user.ID, keep)
		if err != nil {
			t.Error(err)
		}
		revoked <- n
	}()
	testutil.Eventually(t, 10*time.Second, "the sign-out to wait", func() (bool, string) {
		return testutil.Value[bool](t, pool, `select exists (select 1 from pg_stat_activity
			where datname = current_database() and wait_event_type = 'Lock')`), ""
	})
	testutil.NoError(t, tx.Commit(ctx))
	if n := <-revoked; n != 2 {
		t.Errorf("%d sessions revoked, want 2", n)
	}
	if left := testutil.Value[string](t, pool, `select string_agg(id::text, ' ') from auth_session`); left != keep {
		t.Errorf("sessions left: %s, want %s", left, keep)
	}
}

// A credential cannot be created from a session that ended in the meantime.
func TestEndedSessionCreatesNoCredential(t *testing.T) {
	ctx := context.Background()
	pool := testutil.DB(t)
	sessions := testutil.Sessions(pool)
	user := testutil.CreateUser(t, pool, testutil.UserOptions{})
	other := testutil.CreateUser(t, pool, testutil.UserOptions{})
	perms, _ := auth.ParsePermSet([]string{auth.PermClipsRead})
	ended := testutil.WebSession(t, pool, user.ID)
	testutil.Exec(t, pool, `delete from auth_session where id = $1`, ended)
	for name, id := range map[string]string{"ended": ended, "another user's": testutil.WebSession(t, pool, other.ID)} {
		if _, _, err := sessions.CreateAPIToken(ctx, user.ID, id, "script", perms, nil); !errors.Is(err, auth.ErrSessionEnded) {
			t.Errorf("API token from the %s session: %v", name, err)
		}
	}
	if _, _, err := sessions.CreateAPIToken(ctx, user.ID, testutil.WebSession(t, pool, user.ID), "script", perms, nil); err != nil {
		t.Errorf("API token from a live session: %v", err)
	}
}
