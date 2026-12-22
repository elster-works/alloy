package db_test

import (
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/elster-works/funkbild/server/internal/testutil"
)

func violates(t *testing.T, conn *pgx.Conn, constraint, sql string, args ...any) {
	t.Helper()
	_, err := conn.Exec(t.Context(), sql, args...)
	if err == nil || !strings.Contains(err.Error(), constraint) {
		t.Errorf("%s\n%v: error %v, want a violation of %s", sql, args, err, constraint)
	}
}

func run(t *testing.T, conn *pgx.Conn, sql string, args ...any) {
	t.Helper()
	if _, err := conn.Exec(t.Context(), sql, args...); err != nil {
		t.Fatalf("%s\n%v: %v", sql, args, err)
	}
}

func TestAuthAccountIssuerMigration(t *testing.T) {
	conn, migrate := databaseBefore(t, "auth_account_issuer")
	run(t, conn, `insert into "user" (username) values ('alice'), ('bob')`)
	run(t, conn, `insert into auth_account (user_id, provider_id, provider_account_id)
		select id, 'oidc', 'sub-' || username from "user"`)
	migrate()

	var unknown int
	testutil.NoError(t, conn.QueryRow(t.Context(), `select count(*) from auth_account where issuer is null`).Scan(&unknown))
	if unknown != 2 {
		t.Fatalf("%d links without an issuer, want both kept", unknown)
	}

	// The operator's statement (docs/oidc.md), then the new uniqueness.
	run(t, conn, `UPDATE auth_account SET issuer = 'https://idp.example.com' WHERE provider_id = 'oidc' AND issuer IS NULL;`)
	const link = `insert into auth_account (user_id, provider_id, issuer, uid_claim, provider_account_id)
		select id, 'oidc', $1, $2, 'sub-alice' from "user" where username = 'bob'`
	run(t, conn, link, "https://other.example.com", "sub")
	run(t, conn, link, "https://idp.example.com", "email")
	violates(t, conn, "auth_account_identity_idx", link, "https://idp.example.com", "sub")
}

func TestStorageQuotaRequiresBytesMigration(t *testing.T) {
	conn, migrate := databaseBefore(t, "storage_quota_requires_bytes")
	run(t, conn, `insert into permission_group (slug, name, permissions, storage_quota_mode, storage_quota_bytes) values
		('broken', 'Broken', '{}', 'limit', null),
		('valid', 'Valid', '{}', 'limit', 5),
		('open', 'Open', '{}', 'unlimited', null)`)
	run(t, conn, `insert into "user" (username, storage_quota_mode, storage_quota_bytes) values
		('broken', 'limit', null), ('valid', 'limit', 5), ('plain', 'inherit', null)`)
	migrate()

	for query, want := range map[string]string{
		`select string_agg(slug || ' ' || storage_quota_mode || ' ' || coalesce(storage_quota_bytes::text, '-'), ', ' order by slug)
			from permission_group where slug in ('broken', 'open', 'valid')`: "broken inherit -, open unlimited -, valid limit 5",
		`select string_agg(username || ' ' || storage_quota_mode || ' ' || coalesce(storage_quota_bytes::text, '-'), ', ' order by username)
			from "user"`: "broken unlimited -, plain inherit -, valid limit 5",
	} {
		var got string
		testutil.NoError(t, conn.QueryRow(t.Context(), query).Scan(&got))
		if got != want {
			t.Errorf("rules after the migration: %s, want %s", got, want)
		}
	}

	for _, rule := range []struct {
		mode  string
		bytes any
		valid bool
	}{
		{"limit", nil, false},
		{"limit", 0, false},
		{"limit", -1, false},
		{"limit", int64(1) << 53, false},
		{"inherit", 5, false},
		{"unlimited", 5, false},
		{"limit", 1, true},
		{"limit", int64(1)<<53 - 1, true},
		{"inherit", nil, true},
		{"unlimited", nil, true},
	} {
		for constraint, update := range map[string]string{
			"permission_group_storage_quota_check": `update permission_group set storage_quota_mode = $1, storage_quota_bytes = $2 where slug = 'valid'`,
			"user_storage_quota_check":             `update "user" set storage_quota_mode = $1, storage_quota_bytes = $2 where username = 'valid'`,
		} {
			if rule.valid {
				run(t, conn, update, rule.mode, rule.bytes)
			} else {
				violates(t, conn, constraint, update, rule.mode, rule.bytes)
			}
		}
	}
}
