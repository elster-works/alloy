package oidc

import (
	"math"
	"regexp"
	"strconv"
	"strings"
)

// Role is a user role a provider's role claim can grant.
type Role string

const (
	RoleUser  Role = "user"
	RoleAdmin Role = "admin"
)

// Profile is what a sign-in learns about the provider identity.
type Profile struct {
	// ProviderAccountID is the stable id from the UID claim (falling back to
	// "id" when the UID claim is "sub", for OAuth providers without OIDC).
	ProviderAccountID string
	// UsernameHint is the trimmed username claim, or "".
	UsernameHint string
	// AvatarURL is the avatar claim when it is an http(s) URL, or "".
	AvatarURL string
	// Role is "" when the provider sent no usable role claim.
	Role Role
	// StorageQuotaBytes is nil when the provider sent no usable quota claim.
	StorageQuotaBytes *int64
}

const gib = 1 << 30

// ProfileFromClaims builds the profile from the ID token claims merged with
// the userinfo response (userinfo wins), using the configured claim names.
func ProfileFromClaims(claims map[string]any, s Settings) (*Profile, error) {
	uidClaim := orDefault(s.UIDClaim, DefaultUIDClaim)
	id := stringClaim(claims, uidClaim)
	if id == "" && uidClaim == "sub" {
		id = stringClaim(claims, "id")
	}
	if id == "" {
		return nil, failf(StageProfile, msgMissingSubject, "claim %q is missing or empty", uidClaim)
	}
	return &Profile{
		ProviderAccountID: id,
		UsernameHint:      stringClaim(claims, orDefault(s.UsernameClaim, DefaultUsernameClaim)),
		AvatarURL:         httpURLClaim(claims, orDefault(s.AvatarClaim, DefaultAvatarClaim)),
		Role:              roleFromClaim(claims[orDefault(s.RoleClaim, DefaultRoleClaim)]),
		StorageQuotaBytes: quotaFromClaim(claims[orDefault(s.QuotaClaim, DefaultQuotaClaim)]),
	}, nil
}

// stringClaim is a string claim trimmed, or "" when it is absent, not a
// string, or blank.
func stringClaim(claims map[string]any, key string) string {
	if key == "" {
		return ""
	}
	s, _ := claims[key].(string)
	return strings.TrimSpace(s)
}

func httpURLClaim(claims map[string]any, key string) string {
	value := stringClaim(claims, key)
	if value == "" {
		return ""
	}
	u, err := parseURL(value)
	if err != nil || !isHTTPScheme(u.Scheme) {
		return ""
	}
	return u.String()
}

// roleFromClaim reads a role from a string, or from a list where admin wins
// over any other recognised role.
func roleFromClaim(value any) Role {
	switch v := value.(type) {
	case string:
		return roleFromString(v)
	case []any:
		var first Role
		for _, item := range v {
			s, ok := item.(string)
			if !ok {
				continue
			}
			role := roleFromString(s)
			if role == RoleAdmin {
				return RoleAdmin
			}
			if first == "" {
				first = role
			}
		}
		return first
	}
	return ""
}

func roleFromString(value string) Role {
	switch Role(strings.ToLower(strings.TrimSpace(value))) {
	case RoleUser:
		return RoleUser
	case RoleAdmin:
		return RoleAdmin
	}
	return ""
}

// quotaFromClaim reads a quota in GiB (a number or a numeric string) and
// returns it in bytes; anything else, zero or negative, or beyond 2^53
// bytes means no quota claim.
func quotaFromClaim(value any) *int64 {
	var n float64
	switch v := value.(type) {
	case float64:
		n = v
	case string:
		if v == "" {
			return nil
		}
		n = jsNumber(v)
	default:
		return nil
	}
	if math.IsNaN(n) || math.IsInf(n, 0) || n <= 0 {
		return nil
	}
	bytes := math.Floor(n*gib + 0.5) // Math.round
	if bytes <= 0 || bytes > 1<<53-1 {
		return nil
	}
	b := int64(bytes)
	return &b
}

var (
	jsDecimal = regexp.MustCompile(`^[+-]?(\d+\.?\d*|\.\d+)([eE][+-]?\d+)?$`)
	jsRadix   = regexp.MustCompile(`^0([xXoObB])([0-9a-fA-F]+)$`)
)

// jsNumber converts a string as JavaScript's Number() does, except that
// infinities come back as NaN (callers refuse both).
func jsNumber(s string) float64 {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0
	}
	if jsDecimal.MatchString(s) {
		n, err := strconv.ParseFloat(s, 64)
		if err != nil {
			return math.NaN()
		}
		return n
	}
	if m := jsRadix.FindStringSubmatch(s); m != nil {
		base := map[byte]int{'x': 16, 'o': 8, 'b': 2}[strings.ToLower(m[1])[0]]
		n, err := strconv.ParseUint(m[2], base, 64)
		if err != nil {
			return math.NaN()
		}
		return float64(n)
	}
	return math.NaN()
}
