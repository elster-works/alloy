package identity

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"

	"github.com/zekurio/alloy/server/internal/auth"
	"github.com/zekurio/alloy/server/internal/db"
	"github.com/zekurio/alloy/server/internal/httpx"
)

// Username and display name limits count UTF-16 code units like the web client.
const (
	UsernameMinLength    = 1
	UsernameMaxLength    = 24
	DisplayNameMaxLength = 48
	// Numeric suffixes tried before random ones when a username is taken.
	maxUsernameSuffix = 100
)

// Fixed segments under the users routes: a user named "search" would be
// shadowed by the search route (lookups ignore case), and "me" is the self
// alias.
var reservedUsernames = map[string]bool{"me": true, "search": true}

// hasControl reports control characters (Cc) and anything that is not valid
// UTF-8, which stands in for lone surrogates (Cs): a decoded JSON string
// carries them as U+FFFD or invalid bytes.
func hasControl(s string) bool {
	if !utf8.ValidString(s) {
		return true
	}
	for _, r := range s {
		if unicode.Is(unicode.Cc, r) || unicode.Is(unicode.Cs, r) {
			return true
		}
	}
	return false
}

// NormalizeUsername trims a requested username and checks it: 1–24
// characters, no slashes or control characters, not a path dot-segment and
// not reserved. The error is a 400 invalid_username with the reason.
func NormalizeUsername(input string) (string, error) {
	username := strings.TrimSpace(input)
	if n := httpx.JSLength(username); n < UsernameMinLength || n > UsernameMaxLength {
		return "", invalidUsername(fmt.Sprintf("Username must be between %d and %d characters.",
			UsernameMinLength, UsernameMaxLength))
	}
	if hasControl(username) || strings.ContainsAny(username, `/\`) {
		return "", invalidUsername("Username cannot contain slashes or control characters.")
	}
	if username == "." || username == ".." {
		return "", invalidUsername("Username cannot be a path dot-segment.")
	}
	if reservedUsernames[strings.ToLower(username)] {
		return "", invalidUsername("That username is reserved.")
	}
	return username, nil
}

// NormalizeDisplayName trims a display name. Display names are free-form, so
// only length and control characters are policed: no uniqueness, no slug
// rules. Newlines and other control characters would break the single-line
// label in embeds and chips. An empty value clears the field (nil) rather
// than storing a blank string readers would have to special-case. The error
// is a 400 invalid_display_name.
func NormalizeDisplayName(input string) (*string, error) {
	name := strings.TrimSpace(input)
	if name == "" {
		return nil, nil
	}
	if httpx.JSLength(name) > DisplayNameMaxLength {
		return nil, invalidDisplayName(fmt.Sprintf("Display name must be at most %d characters.", DisplayNameMaxLength))
	}
	if hasControl(name) {
		return nil, invalidDisplayName("Display name cannot contain control characters.")
	}
	return &name, nil
}

// slugifyUsername turns a provider's username claim into a handle:
// lower-case ASCII letters, digits, "_" and "-".
func slugifyUsername(input string) string {
	// Some providers (Entra ID among them) send an email-shaped username;
	// its local part is the name, the domain is the same for everyone. A
	// leading "@" is a handle prefix rather than the start of a domain.
	name := strings.TrimLeft(input, "@")
	if at := strings.IndexByte(name, '@'); at >= 0 {
		name = name[:at]
	}
	// Strip combining diacritics by decomposing, then dropping the marks.
	name = norm.NFKD.String(name)
	var b strings.Builder
	b.Grow(len(name))
	pendingHyphen := false
	for _, r := range strings.ToLower(stripCombining(name)) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '_' || r == '-' {
			// Anything else becomes a hyphen; runs collapse into one.
			if pendingHyphen {
				b.WriteByte('-')
				pendingHyphen = false
			}
			b.WriteRune(r)
			continue
		}
		pendingHyphen = true
	}
	if pendingHyphen {
		b.WriteByte('-')
	}
	slug := collapseHyphens(b.String())
	// No "-foo-" handles.
	slug = strings.Trim(slug, "-")
	if len(slug) > UsernameMaxLength {
		slug = slug[:UsernameMaxLength]
	}
	return slug
}

// stripCombining drops the combining diacritical marks, U+0300–U+036F.
func stripCombining(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= 0x0300 && r <= 0x036f {
			return -1
		}
		return r
	}, s)
}

func collapseHyphens(s string) string {
	if !strings.Contains(s, "--") {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	prev := rune(0)
	for _, r := range s {
		if r == '-' && prev == '-' {
			continue
		}
		b.WriteRune(r)
		prev = r
	}
	return b.String()
}

// UsernameFromHint is the username an OIDC username claim maps to,
// slugified as at sign-up, or "" when the claim is missing or yields no
// usable username; then the provider leaves the username alone.
func UsernameFromHint(hint *string) string {
	if hint == nil {
		return ""
	}
	slug := slugifyUsername(*hint)
	if len(slug) < UsernameMinLength || reservedUsernames[slug] {
		return ""
	}
	return slug
}

// usernameCandidates lists, in order of preference, the usernames to try for
// a new account named after hint: the slug (or "user"), then the slug with a
// numeric suffix 2–100, trimmed so the result never exceeds the maximum.
func usernameCandidates(hint *string) []string {
	base := ""
	if hint != nil {
		base = slugifyUsername(*hint)
	}
	if len(base) < UsernameMinLength {
		base = "user"
	}
	trim := func(reserve int) string {
		if len(base) > reserve {
			return base[:reserve]
		}
		return base
	}
	out := make([]string, 0, maxUsernameSuffix)
	out = append(out, base)
	for i := 2; i <= maxUsernameSuffix; i++ {
		suffix := strconv.Itoa(i)
		out = append(out, trim(UsernameMaxLength-len(suffix))+suffix)
	}
	return out
}

// firstFreeUsername returns the first candidate no account holds (compared
// case-insensitively) and that is not reserved, or "". One query checks them
// all.
func firstFreeUsername(ctx context.Context, q db.Querier, candidates []string) (string, error) {
	lowered := make([]string, len(candidates))
	for i, c := range candidates {
		lowered[i] = strings.ToLower(c)
	}
	rows, err := q.Query(ctx,
		`select lower(username) from "user" where lower(username) = any($1)`, lowered)
	if err != nil {
		return "", err
	}
	taken := map[string]bool{}
	var name string
	for rows.Next() {
		if err := rows.Scan(&name); err != nil {
			rows.Close()
			return "", err
		}
		taken[name] = true
	}
	if err := rows.Err(); err != nil {
		return "", err
	}
	for i, c := range candidates {
		if !taken[lowered[i]] && !reservedUsernames[lowered[i]] {
			return c, nil
		}
	}
	return "", nil
}

// GenerateUniqueUsername picks a free username for a new account named after
// an OIDC username claim. It does not reserve the name: a concurrent sign-up
// can still take it, and the insert then fails on the unique index.
func GenerateUniqueUsername(ctx context.Context, q db.Querier, hint *string) (string, error) {
	candidates := usernameCandidates(hint)
	name, err := firstFreeUsername(ctx, q, candidates)
	if err != nil || name != "" {
		return name, err
	}
	base := candidates[0]
	random := make([]string, 10)
	for i := range random {
		suffix := auth.RandomToken(4)
		reserve := UsernameMaxLength - len(suffix) - 1
		head := base
		if len(head) > reserve {
			head = head[:reserve]
		}
		random[i] = head + "-" + suffix
	}
	name, err = firstFreeUsername(ctx, q, random)
	if err != nil {
		return "", err
	}
	if name == "" {
		return "", fmt.Errorf("could not allocate a unique username")
	}
	return name, nil
}

// findUserIDByUsernameHint returns the account whose username matches an
// OIDC username claim, as given or as GenerateUniqueUsername would slugify
// it, or "". Sign-in asks that account to link instead of creating a
// suffixed duplicate next to it. Suspended accounts cannot sign in to link,
// so they never match.
func findUserIDByUsernameHint(ctx context.Context, q db.Querier, hint *string) (string, error) {
	if hint == nil {
		return "", nil
	}
	var candidates []string
	exact := strings.ToLower(strings.TrimSpace(*hint))
	if exact != "" {
		candidates = append(candidates, exact)
	}
	if slug := slugifyUsername(*hint); len(slug) >= UsernameMinLength && slug != exact {
		candidates = append(candidates, slug)
	}
	if len(candidates) == 0 {
		return "", nil
	}
	// "a.b" and its slug "a-b" can be held by different users. The exact name
	// wins, so every attempt points at the same account.
	var id string
	err := q.QueryRow(ctx,
		`select id from "user"
		 where lower(username) = any($1) and admin_suspended_at is null
		 order by (lower(username) = $2) desc
		 limit 1`, candidates, exact,
	).Scan(&id)
	if db.IsNoRows(err) {
		return "", nil
	}
	return id, err
}
