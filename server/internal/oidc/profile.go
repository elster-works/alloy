package oidc

import (
	"math"
	"regexp"
	"strconv"
	"strings"
)

// QuotaClaimState classifies what the provider sent for the quota claim.
type QuotaClaimState string

const (
	// QuotaClaimAbsent means the claim was absent, null, or blank.
	QuotaClaimAbsent QuotaClaimState = ""
	// QuotaClaimLimit means the claim gave a positive GiB limit.
	QuotaClaimLimit QuotaClaimState = "limit"
	// QuotaClaimUnlimited means the claim explicitly granted unlimited storage.
	QuotaClaimUnlimited QuotaClaimState = "unlimited"
	// QuotaClaimInvalid means the claim was present and non-empty, but not a valid quota.
	QuotaClaimInvalid QuotaClaimState = "invalid"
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
	// Groups holds the trimmed, deduplicated values from the groups claim, or
	// nil when the provider sent no usable groups claim.
	Groups []string
	// StorageQuotaState classifies the provider's quota claim.
	StorageQuotaState QuotaClaimState
	// StorageQuotaBytes is set when StorageQuotaState is QuotaClaimLimit.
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
	groupsClaim := orDefault(s.GroupsClaim, DefaultGroupsClaim)
	groups := groupsFromClaim(claims[groupsClaim])
	if groups == nil && groupsClaim == DefaultGroupsClaim {
		groups = groupsFromClaim(claims[LegacyRoleClaim])
	}
	quotaState, quotaBytes := quotaFromClaim(claims, orDefault(s.QuotaClaim, DefaultQuotaClaim))
	return &Profile{
		ProviderAccountID: id,
		UsernameHint:      stringClaim(claims, orDefault(s.UsernameClaim, DefaultUsernameClaim)),
		AvatarURL:         httpURLClaim(claims, orDefault(s.AvatarClaim, DefaultAvatarClaim)),
		Groups:            groups,
		StorageQuotaState: quotaState,
		StorageQuotaBytes: quotaBytes,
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

// groupsFromClaim reads group names from a string or string array claim.
// Returns nil when the claim is absent or not a usable string/list.
func groupsFromClaim(value any) []string {
	switch v := value.(type) {
	case string:
		s := strings.TrimSpace(v)
		if s == "" {
			return nil
		}
		return []string{s}
	case []any:
		seen := make(map[string]struct{}, len(v))
		out := make([]string, 0, len(v))
		for _, item := range v {
			raw, ok := item.(string)
			if !ok {
				continue
			}
			s := strings.TrimSpace(raw)
			if s == "" {
				continue
			}
			key := strings.ToLower(s)
			if _, dup := seen[key]; dup {
				continue
			}
			seen[key] = struct{}{}
			out = append(out, s)
		}
		return out
	}
	return nil
}

// quotaFromClaim reads a quota in GiB (a number or a numeric string) or the
// keyword "unlimited". Absent, null, or blank values return QuotaClaimAbsent;
// any other non-usable value (zero, negative, non-numeric, beyond 2^53 bytes)
// returns QuotaClaimInvalid.
func quotaFromClaim(claims map[string]any, key string) (QuotaClaimState, *int64) {
	if key == "" {
		return QuotaClaimAbsent, nil
	}
	value, ok := claims[key]
	if !ok || value == nil {
		return QuotaClaimAbsent, nil
	}
	var n float64
	switch v := value.(type) {
	case float64:
		n = v
	case string:
		trimmed := strings.TrimSpace(v)
		if trimmed == "" {
			return QuotaClaimAbsent, nil
		}
		if strings.EqualFold(trimmed, "unlimited") {
			return QuotaClaimUnlimited, nil
		}
		n = jsNumber(trimmed)
	default:
		return QuotaClaimInvalid, nil
	}
	if math.IsNaN(n) || math.IsInf(n, 0) || n <= 0 {
		return QuotaClaimInvalid, nil
	}
	bytes := math.Floor(n*gib + 0.5) // Math.round
	if bytes <= 0 || bytes > 1<<53-1 {
		return QuotaClaimInvalid, nil
	}
	b := int64(bytes)
	return QuotaClaimLimit, &b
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
