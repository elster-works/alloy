package server_test

import (
	"errors"
	"testing"
	"time"

	"github.com/elster-works/funkbild/server/internal/httpx"
	"github.com/elster-works/funkbild/server/internal/identity"
	"github.com/elster-works/funkbild/server/internal/logx"
	"github.com/elster-works/funkbild/server/internal/server"
	"github.com/elster-works/funkbild/server/internal/testutil"
)

func TestAccountDeletionSurvivesRestart(t *testing.T) {
	ctx := t.Context()
	e := testutil.Env(t, testutil.DatabaseURL(t), map[string]string{"FUNKBILD_DB_POOL_MAX": "1"})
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
