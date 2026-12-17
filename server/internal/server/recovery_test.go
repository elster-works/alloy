package server_test

import (
	"errors"
	"testing"
	"time"

	"github.com/zekurio/alloy/server/internal/games"
	"github.com/zekurio/alloy/server/internal/httpx"
	"github.com/zekurio/alloy/server/internal/identity"
	"github.com/zekurio/alloy/server/internal/logx"
	"github.com/zekurio/alloy/server/internal/server"
	"github.com/zekurio/alloy/server/internal/testutil"
)

func TestAccountDeletionSurvivesRestart(t *testing.T) {
	ctx := t.Context()
	e := testutil.Env(t, testutil.DatabaseURL(t), map[string]string{"ALLOY_DB_POOL_MAX": "1"})
	open := func() *server.App {
		t.Helper()
		a, err := server.New(ctx, e, logx.Discard())
		testutil.NoError(t, err)
		return a
	}
	first := open()
	var pending, suspended string
	func() {
		defer first.Close()
		pending = testutil.CreateUser(t, first.DB, testutil.UserOptions{}).ID
		suspended = testutil.CreateUser(t, first.DB, testutil.UserOptions{}).ID
		if _, err := first.DB.Exec(ctx, `insert into clip(author_id,title) values ($1,'remaining'),($2,'kept')`, pending, suspended); err != nil {
			t.Fatal(err)
		}
		if _, _, err := first.Identity.DisableUser(ctx, suspended, identity.DisabledByAdministrator); err != nil {
			t.Fatal(err)
		}
		if found, err := first.Identity.BeginDeletion(ctx, pending, identity.DisabledBySelf); err != nil || !found {
			t.Fatalf("begin deletion: %v", err)
		}
		// Simulate process loss before the next clip is removed.
	}()
	second := open()
	defer second.Close()
	conflict := func(err error) {
		t.Helper()
		var apiErr *httpx.Error
		if !errors.As(err, &apiErr) || apiErr.Code != "account_deletion_in_progress" {
			t.Fatalf("reactivation during pending deletion: %v", err)
		}
	}
	conflict(second.Identity.ReactivateMe(ctx, pending))
	active := identity.StatusActive
	_, err := second.Identity.UpdateUserAsAdmin(ctx, pending, identity.AdminUserPatch{Status: &active})
	conflict(err)
	testutil.NoError(t, second.Start(ctx))
	testutil.Eventually(t, 10*time.Second, "account deletion to resume", func() (bool, string) {
		var gone, kept bool
		err := second.DB.QueryRow(ctx, `select not exists(select from "user" where id=$1) and not exists(select from clip where author_id=$1),
   exists(select from "user" u join clip c on c.author_id=u.id where u.id=$2 and u.admin_suspended_at is not null and u.deletion_requested_at is null)`, pending, suspended).Scan(&gone, &kept)
		if err != nil || !kept {
			t.Fatalf("suspended account disturbed: %v", err)
		}
		return gone, "account still present"
	})
}

// TestDisabledAuthorLeavesClipCountsAtOnce: the clip counts are reused for
// up to 30 seconds, but a change of an author's disabled state made by this
// process shows in the next read.
func TestDisabledAuthorLeavesClipCountsAtOnce(t *testing.T) {
	ctx := t.Context()
	a, err := server.New(ctx, testutil.Env(t, testutil.DatabaseURL(t), nil), logx.Discard())
	testutil.NoError(t, err)
	defer a.Close()
	author := testutil.CreateUser(t, a.DB, testutil.UserOptions{}).ID
	game := testutil.Value[string](t, a.DB, `insert into game (source, name, slug) values ('custom', 'Game', 'game') returning id`)
	testutil.Exec(t, a.DB, `insert into clip (author_id, title, status, privacy, game_id, game, published_at)
		values ($1, 'clip', 'ready', 'public', $2, 'Game', now())`, author, game)
	expect := func(step string, want int) {
		t.Helper()
		counts, err := a.Games.ClipCounts(ctx)
		testutil.NoError(t, err)
		if got := counts.Game(game, games.MediaVideo); got != want {
			t.Fatalf("%s: the game counts %d clips, want %d", step, got, want)
		}
	}
	status := func(s string) identity.AdminUserPatch { return identity.AdminUserPatch{Status: &s} }

	expect("at first", 1)
	_, err = a.Identity.DisableSelf(ctx, author)
	testutil.NoError(t, err)
	expect("after the author disabled the account", 0)
	_, err = a.Identity.ReactivateSelf(ctx, author)
	testutil.NoError(t, err)
	expect("after the author reactivated it", 1)
	_, err = a.Identity.UpdateUserAsAdmin(ctx, author, status(identity.StatusDisabled))
	testutil.NoError(t, err)
	expect("after an administrator suspended it", 0)
	_, err = a.Identity.UpdateUserAsAdmin(ctx, author, status(identity.StatusActive))
	testutil.NoError(t, err)
	expect("after an administrator activated it", 1)
	_, err = a.Identity.BeginDeletion(ctx, author, identity.DisabledBySelf)
	testutil.NoError(t, err)
	expect("after deletion began", 0)
}
