package db_test

import (
	"context"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/jackc/pgx/v5"

	"github.com/zekurio/alloy/server/internal/db"
	"github.com/zekurio/alloy/server/internal/testutil"
	"github.com/zekurio/alloy/server/migrations"
)

func emptyDatabase(t *testing.T) *pgx.Conn {
	t.Helper()
	conn, err := pgx.Connect(t.Context(), testutil.EmptyDatabaseURL(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close(context.Background()) })
	return conn
}

func TestRefusePreV1Database(t *testing.T) {
	ctx := t.Context()
	conn := emptyDatabase(t)
	if _, err := conn.Exec(ctx, `create schema drizzle; create table drizzle.__drizzle_migrations (id integer);
		create table clip(title text); insert into clip values ('keep me')`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Migrate(ctx, conn, migrations.FS); err == nil || !strings.Contains(err.Error(), "pre-1.0") {
		t.Fatalf("startup error = %v", err)
	}
	var untouched bool
	if err := conn.QueryRow(ctx, `select title='keep me' and to_regclass('public.alloy_migration') is null from clip`).Scan(&untouched); err != nil || !untouched {
		t.Fatalf("old database changed: %v", err)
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
	pool := testutil.DB(t)
	var zone string
	if err := pool.QueryRow(t.Context(), "show timezone").Scan(&zone); err != nil || zone != "UTC" {
		t.Fatalf("session time zone %q: %v", zone, err)
	}
}
