package auth_test

import (
	"context"
	"reflect"
	"testing"

	"github.com/elster-works/funkbild/server/internal/auth"
	"github.com/elster-works/funkbild/server/internal/testutil"
)

// sessionRow must produce exactly what pgx's own Scan produces, values and
// errors alike.
func TestSessionRowMatchesScan(t *testing.T) {
	pool := testutil.DB(t)
	ctx := context.Background()
	testutil.Exec(t, pool, `insert into "user" (id, username) values ('00000000-0000-0000-0000-000000000001', 'plain')`)
	testutil.Exec(t, pool, `insert into "user" (id, username, display_name, image, banner, status, disabled_at,
		admin_suspended_at, storage_quota_mode, storage_quota_bytes, clip_announcements_enabled, theme_preferences, created_at)
		values ('ffffffff-abcd-4ef0-8123-0123456789ab', 'full', 'Ünïcode name', '/img', '/banner',
		'disabled', '1999-12-31 23:59:59.999999+00', '2038-01-19 03:14:08.5+00', 'limit', 9007199254740991, false,
		'{"accent": "#fff", "nested": {"a": [1, 2]}}', '0001-01-01 00:00:00+00')`)
	testutil.Exec(t, pool, `insert into user_group (user_id, group_id)
		select 'ffffffff-abcd-4ef0-8123-0123456789ab', id from permission_group where slug = 'admin'`)
	testutil.Exec(t, pool, `insert into auth_session (token_hash, user_id, expires_at, last_seen_at) values
		('t1', '00000000-0000-0000-0000-000000000001', now() + interval '1 day', now()),
		('t2', 'ffffffff-abcd-4ef0-8123-0123456789ab', '9999-12-31 23:59:59.999999+00', '1970-01-01 00:00:00+00'),
		('t3', '00000000-0000-0000-0000-000000000001', 'infinity', now()),
		('t4', '00000000-0000-0000-0000-000000000001', '12000-01-01 00:00:00+00', now())`)
	testutil.Exec(t, pool, `update auth_session set ip_address = '203.0.113.9', user_agent = '', client_kind = 'device', permissions = ARRAY['clips:read','clips:upload_draft'], device_name = 'Office' where token_hash = 't2'`)

	query := auth.SessionLookupSQL
	for _, token := range []string{"t1", "t2", "t3", "t4"} {
		var fast, slow auth.SessionData
		fastErr := pool.QueryRow(ctx, query, token).Scan(auth.SessionRowScanner(&fast))
		slowErr := auth.SessionRowScanSlow(&slow, pool.QueryRow(ctx, query, token).Scan)
		if (fastErr == nil) != (slowErr == nil) || (fastErr != nil && fastErr.Error() != slowErr.Error()) {
			t.Errorf("%s: errors differ: %v vs %v", token, fastErr, slowErr)
			continue
		}
		if !reflect.DeepEqual(fast, slow) {
			t.Errorf("%s: decoded\n%+v\npgx scanned\n%+v", token, fast, slow)
		}
		if fastErr == nil && fast.Session.ID == "" {
			t.Errorf("%s: nothing decoded", token)
		}
	}
}

func BenchmarkSessionRow(b *testing.B) {
	pool := testutil.DB(b)
	user := testutil.CreateUser(b, pool, testutil.UserOptions{DisplayName: "Bench"})
	cookie := testutil.SessionCookie(b, pool, user.ID)
	query := auth.SessionLookupSQL
	hash := auth.HashToken(cookie.Value)
	b.Run("decode", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			var d auth.SessionData
			if err := pool.QueryRow(b.Context(), query, hash).Scan(auth.SessionRowScanner(&d)); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("pgxscan", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			var d auth.SessionData
			if err := auth.SessionRowScanSlow(&d, pool.QueryRow(b.Context(), query, hash).Scan); err != nil {
				b.Fatal(err)
			}
		}
	})
}
