package identity

import (
	"strings"
	"testing"

	"github.com/elster-works/funkbild/server/internal/testutil"
)

func TestNormalizeUsername(t *testing.T) {
	cases := []struct {
		in, want, code string
	}{
		{"alice", "alice", ""},
		{"  Alice  ", "Alice", ""},
		{"\u00a0bob\ufeff", "bob\ufeff", ""}, // A byte order mark is not Unicode whitespace.
		{"a", "a", ""},
		{strings.Repeat("x", 24), strings.Repeat("x", 24), ""},
		{strings.Repeat("x", 25), "", "invalid_username"},
		// Code points count, not UTF-16 code units or bytes.
		{strings.Repeat("😀", 24), strings.Repeat("😀", 24), ""},
		{strings.Repeat("😀", 25), "", "invalid_username"},
		{strings.Repeat("é", 24), strings.Repeat("é", 24), ""},
		{"", "", "invalid_username"},
		{"   ", "", "invalid_username"},
		{"a/b", "", "invalid_username"},
		{`a\b`, "", "invalid_username"},
		{"a\x00b", "", "invalid_username"},
		{"a\u0085b", "", "invalid_username"}, // C1 control
		{"\u0085a", "a", ""},
		{"a\x7fb", "", "invalid_username"},
		{"a\xffb", "", "invalid_username"}, // invalid UTF-8 stands for a lone surrogate
		{".", "", "invalid_username"},
		{"..", "", "invalid_username"},
		{"...", "...", ""},
		{"me", "", "invalid_username"},
		{"ME", "", "invalid_username"},
		{"Search", "", "invalid_username"},
		{"mee", "mee", ""},
		{"user name", "user name", ""},
		{"Ünïcødé", "Ünïcødé", ""},
	}
	for _, c := range cases {
		got, err := NormalizeUsername(c.in)
		if errCode(err) != c.code || got != c.want {
			t.Errorf("NormalizeUsername(%q) = %q, %v; want %q, code %q", c.in, got, err, c.want, c.code)
		}
	}
}

func TestNormalizeDisplayName(t *testing.T) {
	cases := []struct {
		in   string
		want *string
		code string
	}{
		{"Alice", new("Alice"), ""},
		{"  Alice B  ", new("Alice B"), ""},
		{"", nil, ""},
		{"   ", nil, ""},
		{strings.Repeat("x", 48), new(strings.Repeat("x", 48)), ""},
		{strings.Repeat("x", 49), nil, "invalid_display_name"},
		{strings.Repeat("😀", 48), new(strings.Repeat("😀", 48)), ""},
		{strings.Repeat("😀", 49), nil, "invalid_display_name"},
		{"a\nb", nil, "invalid_display_name"},
		{"a/b", new("a/b"), ""},
	}
	for _, c := range cases {
		got, err := NormalizeDisplayName(c.in)
		if errCode(err) != c.code || (got == nil) != (c.want == nil) || (got != nil && *got != *c.want) {
			t.Errorf("NormalizeDisplayName(%q) = %v, %v; want %v, code %q", c.in, got, err, c.want, c.code)
		}
	}
}

func TestSlugifyAndUsernameFromHint(t *testing.T) {
	cases := []struct {
		in, slug, fromHint string
	}{
		{"Alice", "alice", "alice"},
		{"alice@example.com", "alice", "alice"},
		{"@@handle@example.com", "handle", "handle"},
		{"José Álvarez", "jose-alvarez", "jose-alvarez"},
		{"Ｆｕｌｌｗｉｄｔｈ", "fullwidth", "fullwidth"}, // NFKD compatibility
		{"ﬁle", "file", "file"},
		{"a..b", "a-b", "a-b"},
		{"a.-b", "a-b", "a-b"},
		{"a--b", "a-b", "a-b"},
		{"--x--", "x", "x"},
		{"under_score", "under_score", "under_score"},
		{"日本語", "", ""},
		{"ME", "me", ""}, // reserved
		{"search", "search", ""},
		{"", "", ""},
		{"@", "", ""},
		// Trimmed to 24 after the hyphens are stripped, so a hyphen can end it.
		{"abcdefghijklmnopqrstuvw-xyz", "abcdefghijklmnopqrstuvw-", "abcdefghijklmnopqrstuvw-"},
		{strings.Repeat("ab", 20), strings.Repeat("ab", 12), strings.Repeat("ab", 12)},
	}
	for _, c := range cases {
		if got := slugifyUsername(c.in); got != c.slug {
			t.Errorf("slugifyUsername(%q) = %q, want %q", c.in, got, c.slug)
		}
		if got := UsernameFromHint(&c.in); got != c.fromHint {
			t.Errorf("UsernameFromHint(%q) = %q, want %q", c.in, got, c.fromHint)
		}
	}
	if UsernameFromHint(nil) != "" {
		t.Error("UsernameFromHint(nil) is not empty")
	}
}

func TestUsernameCandidates(t *testing.T) {
	long := strings.Repeat("a", 24)
	got := usernameCandidates(&long)
	if len(got) != 100 || got[0] != long || got[1] != strings.Repeat("a", 23)+"2" ||
		got[9] != strings.Repeat("a", 22)+"10" || got[99] != strings.Repeat("a", 21)+"100" {
		t.Errorf("candidates: %d, %q %q %q %q", len(got), got[0], got[1], got[9], got[99])
	}
	if got := usernameCandidates(nil); got[0] != "user" || got[1] != "user2" {
		t.Errorf("fallback candidates: %q %q", got[0], got[1])
	}
}

func TestGenerateUniqueUsername(t *testing.T) {
	f := newFixture(t)
	f.user(named("Alice"))
	f.user(named("alice2"))

	got, err := GenerateUniqueUsername(f.ctx, f.pool, new("alice@corp.example"))
	if err != nil || got != "alice3" {
		t.Fatalf("GenerateUniqueUsername(alice) = %q, %v; want alice3", got, err)
	}
	// "me" is reserved, so its first candidate is "me2".
	got, err = GenerateUniqueUsername(f.ctx, f.pool, new("Me"))
	if err != nil || got != "me2" {
		t.Fatalf("GenerateUniqueUsername(Me) = %q, %v; want me2", got, err)
	}
	got, err = GenerateUniqueUsername(f.ctx, f.pool, new("日本語"))
	if err != nil || got != "user" {
		t.Fatalf("GenerateUniqueUsername(日本語) = %q, %v; want user", got, err)
	}

	// Every numeric suffix taken: a random suffix.
	_, err = f.pool.Exec(f.ctx,
		`insert into "user" (username) select 'bob' union all select 'bob' || g from generate_series(2, 100) g`)
	testutil.NoError(t, err)
	got, err = GenerateUniqueUsername(f.ctx, f.pool, new("bob"))
	if err != nil || !strings.HasPrefix(got, "bob-") || len(got) != len("bob-")+6 {
		t.Fatalf("GenerateUniqueUsername(bob) = %q, %v; want bob-<random>", got, err)
	}
}

func TestFindUserIDByUsernameHint(t *testing.T) {
	f := newFixture(t)
	exact := f.user(named("a.b"))
	slug := f.user(named("a-b"))
	suspended := f.user(named("gone"))
	testutil.Exec(t, f.pool,
		`update "user" set status = 'disabled', admin_suspended_at = now() where id = $1`, suspended.ID)
	cases := []struct {
		hint *string
		want string
	}{
		{new("A.B"), exact.ID}, // the exact name wins over its slug
		{new("a b"), slug.ID},
		{new("gone"), ""},
		{new("nobody"), ""},
		{nil, ""},
	}
	for _, c := range cases {
		got, err := findUserIDByUsernameHint(f.ctx, f.pool, c.hint)
		if err != nil || got != c.want {
			t.Errorf("findUserIDByUsernameHint(%v) = %q, %v; want %q", c.hint, got, err, c.want)
		}
	}
}
