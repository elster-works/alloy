package storage

import (
	"context"
	"testing"

	"github.com/elster-works/funkbild/server/internal/testutil"
)

func TestQuotaRuleValidationAndResolution(t *testing.T) {
	if !InheritQuotaRule().Valid() || !UnlimitedQuotaRule().Valid() || !LimitQuotaRule(1).Valid() || !LimitQuotaRule(MaxQuotaBytes).Valid() {
		t.Fatal("expected valid rules")
	}
	for _, bad := range []QuotaRule{
		{Mode: ""},
		{Mode: "bogus"},
		{Mode: QuotaModeInherit, Bytes: new(int64(10))},
		{Mode: QuotaModeUnlimited, Bytes: new(int64(10))},
		{Mode: QuotaModeLimit, Bytes: nil},
		{Mode: QuotaModeLimit, Bytes: new(int64(0))},
		{Mode: QuotaModeLimit, Bytes: new(int64(-1))},
		{Mode: QuotaModeLimit, Bytes: new(MaxQuotaBytes + 1)},
	} {
		if bad.Valid() {
			t.Errorf("expected invalid rule: %+v", bad)
		}
	}

	// Most generous group wins: unlimited > larger limit > smaller limit > inherit.
	if got := CombineGroupQuotaRules([]QuotaRule{InheritQuotaRule(), LimitQuotaRule(100), LimitQuotaRule(500)}); !got.Equal(LimitQuotaRule(500)) {
		t.Fatalf("combine limits = %+v", got)
	}
	if got := CombineGroupQuotaRules([]QuotaRule{LimitQuotaRule(500), UnlimitedQuotaRule()}); !got.Equal(UnlimitedQuotaRule()) {
		t.Fatalf("combine unlimited = %+v", got)
	}
	if got := CombineGroupQuotaRules([]QuotaRule{InheritQuotaRule()}); !got.Equal(InheritQuotaRule()) {
		t.Fatalf("combine inherit = %+v", got)
	}

	def := new(int64(200))
	assertBytes := func(name string, got *int64, want *int64) {
		t.Helper()
		if (got == nil) != (want == nil) || (got != nil && *got != *want) {
			t.Errorf("%s = %v, want %v", name, got, want)
		}
	}
	// User override always wins over group and default.
	assertBytes("user limit over group unlimited", ResolveQuota(LimitQuotaRule(50), UnlimitedQuotaRule(), def), new(int64(50)))
	assertBytes("user limit over higher group limit", ResolveQuota(LimitQuotaRule(50), LimitQuotaRule(500), def), new(int64(50)))
	assertBytes("user unlimited over group limit", ResolveQuota(UnlimitedQuotaRule(), LimitQuotaRule(500), def), nil)
	// User inherit defers to group, then instance default.
	assertBytes("group limit over default", ResolveQuota(InheritQuotaRule(), LimitQuotaRule(500), def), new(int64(500)))
	assertBytes("group unlimited over default", ResolveQuota(InheritQuotaRule(), UnlimitedQuotaRule(), def), nil)
	assertBytes("fallback to default", ResolveQuota(InheritQuotaRule(), InheritQuotaRule(), def), def)
	assertBytes("fallback to unlimited default", ResolveQuota(InheritQuotaRule(), InheritQuotaRule(), nil), nil)
}

func TestLockedQuotaStateWithGroups(t *testing.T) {
	pool := testutil.DB(t)
	ctx := context.Background()

	// Seed custom groups: tier-a (1000), tier-b (5000), vip (unlimited), mod (inherit).
	testutil.Exec(t, pool, `
		insert into permission_group (slug, name, permissions, storage_quota_mode, storage_quota_bytes) values
			('tier-a', 'Tier A', ARRAY['clips:read']::text[], 'limit', 1000),
			('tier-b', 'Tier B', ARRAY['clips:read']::text[], 'limit', 5000),
			('vip', 'VIP', ARRAY['clips:read']::text[], 'unlimited', null)`)

	defaultCap := new(int64(250))

	// User in default member group (inherit) falls back to defaultCap.
	member := testutil.CreateUser(t, pool, testutil.UserOptions{Username: "member"})
	state, err := LockedQuotaState(ctx, pool, member.ID, defaultCap)
	testutil.NoError(t, err)
	if state.QuotaBytes == nil || *state.QuotaBytes != 250 {
		t.Fatalf("member fallback quota = %v, want 250", state.QuotaBytes)
	}

	// Admin group defaults to unlimited even with a finite instance default.
	admin := testutil.CreateUser(t, pool, testutil.UserOptions{Username: "admin", Role: "admin"})
	state, err = LockedQuotaState(ctx, pool, admin.ID, defaultCap)
	testutil.NoError(t, err)
	if state.QuotaBytes != nil {
		t.Fatalf("admin quota = %d, want unlimited", *state.QuotaBytes)
	}

	// User in tier-a + tier-b gets most generous (5000).
	multi := testutil.CreateUser(t, pool, testutil.UserOptions{Username: "multi", Groups: []string{"tier-a", "tier-b"}})
	state, err = LockedQuotaState(ctx, pool, multi.ID, defaultCap)
	testutil.NoError(t, err)
	if state.QuotaBytes == nil || *state.QuotaBytes != 5000 {
		t.Fatalf("multi group quota = %v, want 5000", state.QuotaBytes)
	}

	// Adding vip makes effective quota unlimited.
	testutil.Exec(t, pool, `insert into user_group (user_id, group_id) select $1, id from permission_group where slug = 'vip'`, multi.ID)
	state, err = LockedQuotaState(ctx, pool, multi.ID, defaultCap)
	testutil.NoError(t, err)
	if state.QuotaBytes != nil {
		t.Fatalf("vip quota = %d, want unlimited", *state.QuotaBytes)
	}

	// Per-user limit override takes precedence over vip (unlimited).
	testutil.Exec(t, pool, `update "user" set storage_quota_mode = 'limit', storage_quota_bytes = 777 where id = $1`, multi.ID)
	state, err = LockedQuotaState(ctx, pool, multi.ID, defaultCap)
	testutil.NoError(t, err)
	if state.QuotaBytes == nil || *state.QuotaBytes != 777 {
		t.Fatalf("user override over vip = %v, want 777", state.QuotaBytes)
	}
}
