package server_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/zekurio/alloy/server/internal/env"
	"github.com/zekurio/alloy/server/internal/logx"
	"github.com/zekurio/alloy/server/internal/server"
	"github.com/zekurio/alloy/server/internal/testutil"
)

func TestExclusiveOwnership(t *testing.T) {
	ctx := t.Context()
	e := testutil.Env(t, testutil.DatabaseURL(t), nil)
	open := func(e *env.Env) *server.App {
		t.Helper()
		a, err := server.New(ctx, e, logx.Discard())
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	first := open(e)
	func() {
		defer first.Close()
		if err := first.Start(ctx); err != nil {
			t.Fatal(err)
		}
		work := filepath.Join(e.Storage.ClipsPath, ".media-work", "running")
		if err := os.MkdirAll(work, 0755); err != nil {
			t.Fatal(err)
		}

		refused := func(other *env.Env, reason string) {
			t.Helper()
			a, err := server.New(ctx, other, logx.Discard())
			if err == nil {
				a.Close()
				t.Fatal("second server accepted")
			}
			if !strings.Contains(err.Error(), reason) {
				t.Fatalf("expected %q, got %v", reason, err)
			}
		}
		refused(testutil.Env(t, e.DatabaseURL, nil), "owns the database")
		other := testutil.Env(t, testutil.EmptyDatabaseURL(t), nil)
		roots := other.Storage
		for _, root := range []string{e.Storage.ClipsPath, e.Storage.ThumbnailsPath, e.Storage.AssetsPath} {
			other.Storage.AssetsPath = root
			refused(other, "already in use")
		}
		if _, err := os.Stat(work); err != nil {
			t.Fatalf("running job disturbed: %v", err)
		}
		conn, err := pgx.Connect(ctx, other.DatabaseURL)
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close(ctx)
		var untouched bool
		if err := conn.QueryRow(ctx, "select to_regclass('public.alloy_migration') is null").Scan(&untouched); err != nil || !untouched {
			t.Fatalf("migration before ownership: %v", err)
		}
		other.Storage = roots
		open(other).Close()
	}()
	open(e).Close()
}
