package db_test

import (
	"context"
	"io/fs"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"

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

func TestRenameGameClassifierReposMigration(t *testing.T) {
	const migration = "0003_rename_game_classifier_repos.sql"
	ctx := t.Context()
	conn := emptyDatabase(t)

	pre := fstest.MapFS{}
	names, err := fs.Glob(migrations.FS, "*.sql")
	testutil.NoError(t, err)
	for _, name := range names {
		if name >= migration {
			continue
		}
		data, err := fs.ReadFile(migrations.FS, name)
		testutil.NoError(t, err)
		pre[name] = &fstest.MapFile{Data: data}
	}
	if _, err := db.Migrate(ctx, conn, pre); err != nil {
		t.Fatalf("apply baseline migrations: %v", err)
	}

	oldTime := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	if _, err := conn.Exec(ctx,
		`insert into instance_setting (key, value, updated_at) values
			('gameIdentification', '{"enabled":false,"url":"http://ml:3003","model":"zekurio/alloy-game-classifier-v1"}', $1),
			('appearance', '{"model":"zekurio/alloy-game-classifier-v1"}', $1)`,
		oldTime); err != nil {
		t.Fatal(err)
	}

	applied, err := db.Migrate(ctx, conn, migrations.FS)
	if err != nil || !slices.Equal(applied, []string{migration}) {
		t.Fatalf("applied %v, want [%s]: %v", applied, migration, err)
	}
	var gotJSON string
	var gotTime time.Time
	if err := conn.QueryRow(ctx, `select value::text, updated_at from instance_setting where key = 'gameIdentification'`).Scan(&gotJSON, &gotTime); err != nil {
		t.Fatal(err)
	}
	if want := `{"url": "http://ml:3003", "model": "elster-works/funkbild-game-classifier-v1", "enabled": false}`; gotJSON != want {
		t.Fatalf("gameIdentification = %s, want %s", gotJSON, want)
	}
	if !gotTime.After(oldTime) {
		t.Fatalf("updated_at = %v, want after %v", gotTime, oldTime)
	}
	if err := conn.QueryRow(ctx, `select value::text, updated_at from instance_setting where key = 'appearance'`).Scan(&gotJSON, &gotTime); err != nil {
		t.Fatal(err)
	}
	if want := `{"model": "zekurio/alloy-game-classifier-v1"}`; gotJSON != want || !gotTime.Equal(oldTime) {
		t.Fatalf("unrelated key changed: value=%s updated_at=%v", gotJSON, gotTime)
	}

	sqlBytes, err := fs.ReadFile(migrations.FS, migration)
	testutil.NoError(t, err)
	cases := []struct {
		name    string
		in      string
		want    string
		changed bool
	}{
		{"v1 pinned", `{"model": "zekurio/alloy-game-classifier-v1@v1.0"}`, `{"model": "elster-works/funkbild-game-classifier-v1@v1.0"}`, true},
		{"nano", `{"model": "zekurio/alloy-game-classifier-v1-nano"}`, `{"model": "elster-works/funkbild-game-classifier-v1-nano"}`, true},
		{"full pinned", `{"model": "zekurio/alloy-game-classifier-v1-full@main"}`, `{"model": "elster-works/funkbild-game-classifier-v1-full@main"}`, true},
		{"poc pinned", `{"model": "zekurio/alloy-game-classifier-poc@poc"}`, `{"model": "elster-works/funkbild-game-classifier-poc@poc"}`, true},
		{"unknown suffix", `{"model": "zekurio/alloy-game-classifier-v1-custom"}`, `{"model": "zekurio/alloy-game-classifier-v1-custom"}`, false},
		{"trailing at", `{"model": "zekurio/alloy-game-classifier-v1@"}`, `{"model": "zekurio/alloy-game-classifier-v1@"}`, false},
		{"custom model", `{"model": "owner/custom"}`, `{"model": "owner/custom"}`, false},
		{"plain bundle", `{"model": "alloy-game-v1"}`, `{"model": "alloy-game-v1"}`, false},
		{"missing model", `{"enabled": true}`, `{"enabled": true}`, false},
		{"numeric model", `{"model": 7}`, `{"model": 7}`, false},
		{"null model", `{"model": null}`, `{"model": null}`, false},
		{"non-object", `["not-an-object"]`, `["not-an-object"]`, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := conn.Exec(ctx,
				`update instance_setting set value = $1::jsonb, updated_at = $2 where key = 'gameIdentification'`,
				tc.in, oldTime); err != nil {
				t.Fatal(err)
			}
			if _, err := conn.Exec(ctx, string(sqlBytes)); err != nil {
				t.Fatal(err)
			}
			var got string
			var at time.Time
			if err := conn.QueryRow(ctx, `select value::text, updated_at from instance_setting where key = 'gameIdentification'`).Scan(&got, &at); err != nil {
				t.Fatal(err)
			}
			if got != tc.want {
				t.Fatalf("value = %s, want %s", got, tc.want)
			}
			if at.After(oldTime) != tc.changed {
				t.Fatalf("updated_at = %v (changed=%v), want changed=%v", at, at.After(oldTime), tc.changed)
			}
		})
	}
}
