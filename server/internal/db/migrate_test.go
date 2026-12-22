package db_test

import (
	"context"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/jackc/pgx/v5"

	"github.com/elster-works/funkbild/server/internal/db"
	"github.com/elster-works/funkbild/server/internal/testutil"
	"github.com/elster-works/funkbild/server/migrations"
)

func emptyDatabase(t *testing.T) *pgx.Conn {
	t.Helper()
	conn, err := pgx.Connect(t.Context(), testutil.EmptyDatabaseURL(t))
	testutil.NoError(t, err)
	t.Cleanup(func() { conn.Close(context.Background()) })
	return conn
}

func TestRefuseAlloyDatabase(t *testing.T) {
	for release, history := range map[string]string{
		"0.x":    `create schema drizzle; create table drizzle.__drizzle_migrations (id integer)`,
		"1.0 rc": `create table alloy_migration (name text)`,
	} {
		t.Run(release, func(t *testing.T) {
			ctx := t.Context()
			conn := emptyDatabase(t)
			if _, err := conn.Exec(ctx, history+`; create table clip(title text); insert into clip values ('keep me')`); err != nil {
				t.Fatal(err)
			}
			if _, err := db.Migrate(ctx, conn, migrations.FS); err == nil || !strings.Contains(err.Error(), "belongs to Alloy") {
				t.Fatalf("startup error = %v", err)
			}
			var untouched bool
			if err := conn.QueryRow(ctx, `select title='keep me' and to_regclass('public.funkbild_migration') is null from clip`).Scan(&untouched); err != nil || !untouched {
				t.Fatalf("old database changed: %v", err)
			}
		})
	}
}

func TestMigrationHistory(t *testing.T) {
	ctx := t.Context()
	conn := emptyDatabase(t)
	files := fstest.MapFS{"0001_create.sql": {Data: []byte("create table a (id int); insert into a values (1)")}}
	migrate := func(want ...string) {
		t.Helper()
		got, err := db.Migrate(ctx, conn, files)
		if err != nil || !slices.Equal(got, want) {
			t.Fatalf("applied %v, want %v: %v", got, want, err)
		}
	}
	migrate("0001_create.sql")
	migrate()
	files["0002_next.sql"] = &fstest.MapFile{Data: []byte("create table b(id int); select 1/0")}
	if _, err := db.Migrate(ctx, conn, files); err == nil {
		t.Fatal("failed migration succeeded")
	}
	files["0002_next.sql"].Data = []byte("create table b(id int)")
	migrate("0002_next.sql")
	files["0001_create.sql"].Data = []byte("select 1")
	if _, err := db.Migrate(ctx, conn, files); err == nil {
		t.Fatal("accepted rewritten migration")
	}
	delete(files, "0002_next.sql")
	if _, err := db.Migrate(ctx, conn, files); err == nil || !strings.Contains(err.Error(), "newer") {
		t.Fatalf("downgrade error = %v", err)
	}
}

func TestDatabaseSession(t *testing.T) {
	if zone := testutil.Value[string](t, testutil.DB(t), "show timezone"); zone != "UTC" {
		t.Fatalf("session time zone %q", zone)
	}
}
