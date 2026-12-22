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

// databaseBefore returns a database with every migration before the one with
// this name (without its number), and a function that applies that one.
func databaseBefore(t *testing.T, name string) (*pgx.Conn, func()) {
	t.Helper()
	names, err := fs.Glob(migrations.FS, "*.sql")
	testutil.NoError(t, err)
	last := slices.IndexFunc(names, func(file string) bool { return strings.HasSuffix(file, "_"+name+".sql") })
	if last < 0 {
		t.Fatalf("no migration named %s", name)
	}
	files := fstest.MapFS{}
	add := func(file string) {
		data, err := fs.ReadFile(migrations.FS, file)
		testutil.NoError(t, err)
		files[file] = &fstest.MapFile{Data: data}
	}
	for _, file := range names[:last] {
		add(file)
	}
	conn := emptyDatabase(t)
	_, err = db.Migrate(t.Context(), conn, files)
	testutil.NoError(t, err)
	return conn, func() {
		t.Helper()
		add(names[last])
		applied, err := db.Migrate(t.Context(), conn, files)
		if err != nil || !slices.Equal(applied, names[last:last+1]) {
			t.Fatalf("applied %v: %v", applied, err)
		}
	}
}

func TestRenameGameClassifierReposMigration(t *testing.T) {
	ctx := t.Context()
	conn, migrate := databaseBefore(t, "rename_game_classifier_repos")

	oldTime := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	if _, err := conn.Exec(ctx,
		`insert into instance_setting (key, value, updated_at) values
			('gameIdentification', '{"enabled":false,"url":"http://ml:3003","model":"zekurio/alloy-game-classifier-v1"}', $1),
			('appearance', '{"model":"zekurio/alloy-game-classifier-v1"}', $1)`,
		oldTime); err != nil {
		t.Fatal(err)
	}

	migrate()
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

	sqlBytes, err := fs.ReadFile(migrations.FS, "0003_rename_game_classifier_repos.sql")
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

func TestReservedGameSlugsMigration(t *testing.T) {
	ctx := t.Context()
	conn, migrate := databaseBefore(t, "reserved_game_slugs")
	const group = "00000000-0000-4000-8000-000000000000"
	slugs := map[string]string{
		"search":                 "search-variant-3",
		"search-variant":         "search-variant",
		"search-variant-2":       "search-variant-2",
		"search-variant-4":       "search-variant-4",
		"uncategorised":          "uncategorised-variant",
		group:                    group + "-variant",
		"search-party":           "search-party",
		"lookup":                 "lookup", // GET /games/lookup always was a game page
		"uncategorised-and-more": "uncategorised-and-more",
	}
	for slug := range slugs {
		_, err := conn.Exec(ctx, `insert into game (source, name, slug) values ('custom', $1, $1)`, slug)
		testutil.NoError(t, err)
	}
	migrate()
	var name, slug string
	testutil.NoError(t, db.ForEach(ctx, conn, []any{&name, &slug}, func() {
		if slug != slugs[name] {
			t.Errorf("%s moved to %s, want %s", name, slug, slugs[name])
		}
		delete(slugs, name)
	}, `select name, slug from game`))
	if len(slugs) != 0 {
		t.Errorf("missing rows: %v", slugs)
	}
}

func TestDropTranscodingQualityMigration(t *testing.T) {
	ctx := t.Context()
	conn, migrate := databaseBefore(t, "drop_transcoding_quality")
	const ladder = `"a":128,"cut":[100,900],"steps":[{"n":"480p","h":480,"fps":30,"cap":false,"mr":2500,"c":"h264","og":true}]}`
	_, err := conn.Exec(ctx, `insert into "user" (username) values ('alice')`)
	testutil.NoError(t, err)
	clips := map[string]struct{ encoded, failed, wantEncoded, wantFailed any }{
		"plain":      {`{"q":22,` + ladder, nil, `{` + ladder, nil},
		"hdr":        {`{"hdr":true,"q":9,` + ladder, `{"hdr":true,"q":30,` + ladder, `{"hdr":true,` + ladder, `{"hdr":true,` + ladder},
		"failed":     {nil, `{"q":22,` + ladder, nil, `{` + ladder},
		"screenshot": {"screenshot:1", nil, "screenshot:1", nil},
		"draft":      {"source-only", nil, "source-only", nil},
	}
	for title, clip := range clips {
		_, err := conn.Exec(ctx, `insert into clip (author_id, title, encode_fingerprint, encode_failed_fingerprint)
			select id, $1, $2, $3 from "user"`, title, clip.encoded, clip.failed)
		testutil.NoError(t, err)
	}
	_, err = conn.Exec(ctx, `insert into instance_setting (key, value) values
		('transcoding', '{"quality":18,"videoCodec":"hevc"}'), ('appearance', '{"quality":18}'),
		('mediaEncodeGeneration', '{"generation":7,"signature":"old","retryFailuresGeneration":5}')`)
	testutil.NoError(t, err)
	// Failures from before the last retry were due for another one anyway.
	for failed := 4; failed <= 7; failed++ {
		_, err := conn.Exec(ctx, `insert into clip (author_id, title, encode_failed_generation)
			select id, 'generation', $1 from "user"`, failed)
		testutil.NoError(t, err)
	}

	migrate()

	var generations string
	testutil.NoError(t, conn.QueryRow(ctx, `select string_agg(encode_failed_generation::text, ' ' order by encode_failed_generation)
		from clip where title = 'generation'`).Scan(&generations))
	if generations != "4 2147483647 2147483647 2147483647" {
		t.Errorf("failed generations %s", generations)
	}

	var title string
	var encoded, failed *string
	testutil.NoError(t, db.ForEach(ctx, conn, []any{&title, &encoded, &failed}, func() {
		text := func(v *string) any {
			if v == nil {
				return nil
			}
			return *v
		}
		if want := clips[title]; text(encoded) != want.wantEncoded || text(failed) != want.wantFailed {
			t.Errorf("%s: encoded %v, failed %v", title, text(encoded), text(failed))
		}
	}, `select title, encode_fingerprint, encode_failed_fingerprint from clip where title <> 'generation'`))
	var settings string
	testutil.NoError(t, conn.QueryRow(ctx, `select string_agg(key || value::text, ' ' order by key) from instance_setting
		where key <> 'mediaEncodeGeneration'`).Scan(&settings))
	if want := `appearance{"quality": 18} transcoding{"videoCodec": "hevc"}`; settings != want {
		t.Errorf("settings %s, want %s", settings, want)
	}
}
