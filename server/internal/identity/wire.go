package identity

import (
	"context"
	"encoding/json"
	"regexp"

	"github.com/elster-works/funkbild/server/internal/auth"
	"github.com/elster-works/funkbild/server/internal/config"
	"github.com/elster-works/funkbild/server/internal/httpx"
)

// OIDCManagedProfile is the OidcManagedProfile schema.
type OIDCManagedProfile struct {
	Username bool `json:"username"`
	Groups   bool `json:"groups"`
	Quota    bool `json:"quota"`
}

// AuthUser is the AuthUser schema: the signed-in account.
type AuthUser struct {
	ID                       string                   `json:"id"`
	Username                 string                   `json:"username"`
	DisplayName              *string                  `json:"displayName"`
	Image                    *string                  `json:"image"`
	Banner                   *string                  `json:"banner"`
	Groups                   []PermissionGroupSummary `json:"groups"`
	Permissions              []string                 `json:"permissions"`
	Status                   string                   `json:"status"`
	DisabledAt               *httpx.Time              `json:"disabledAt"`
	StorageQuotaBytes        *int64                   `json:"storageQuotaBytes"`
	ClipAnnouncementsEnabled bool                     `json:"clipAnnouncementsEnabled"`
	ThemePreferences         json.RawMessage          `json:"themePreferences"`
	OIDCManaged              OIDCManagedProfile       `json:"oidcManaged"`
	CreatedAt                httpx.Time               `json:"createdAt"`
	UpdatedAt                httpx.Time               `json:"updatedAt"`
}

// AuthUser shapes an account for the wire. perms is what the request may do:
// the account's permissions for a browser session, capped by the token for a
// Bearer one.
func (s *Service) AuthUser(ctx context.Context, u *auth.User, perms auth.PermSet) (AuthUser, error) {
	managedUsername, err := s.oidcManagesUsername(ctx, u.ID)
	if err != nil {
		return AuthUser{}, err
	}
	managedGroups, err := s.oidcManagesUserGroups(ctx, u.ID)
	if err != nil {
		return AuthUser{}, err
	}
	managedQuota, err := s.oidcManagesUserQuota(ctx, u.ID)
	if err != nil {
		return AuthUser{}, err
	}
	groups, _, err := s.UserGroups(ctx, s.pool, u.ID)
	if err != nil {
		return AuthUser{}, err
	}
	quota, err := s.EffectiveStorageQuota(ctx, u)
	if err != nil {
		return AuthUser{}, err
	}
	prefs := u.ThemePreferences
	if len(prefs) == 0 {
		prefs = nil // encodes as null
	}
	return AuthUser{
		ID:                       u.ID,
		Username:                 u.Username,
		DisplayName:              u.DisplayName,
		Image:                    u.Image,
		Banner:                   u.Banner,
		Groups:                   groups,
		Permissions:              perms.Names(),
		Status:                   u.Status,
		DisabledAt:               httpx.TimePtr(u.DisabledAt),
		StorageQuotaBytes:        quota,
		ClipAnnouncementsEnabled: u.ClipAnnouncementsEnabled,
		ThemePreferences:         prefs,
		OIDCManaged:              OIDCManagedProfile{Username: managedUsername, Groups: managedGroups, Quota: managedQuota},
		CreatedAt:                httpx.Time(u.CreatedAt),
		UpdatedAt:                httpx.Time(u.UpdatedAt),
	}, nil
}

// SessionInfo is the session object of the Session schema.
type SessionInfo struct {
	ID         string     `json:"id"`
	UserID     string     `json:"userId"`
	ExpiresAt  httpx.Time `json:"expiresAt"`
	CreatedAt  httpx.Time `json:"createdAt"`
	UpdatedAt  httpx.Time `json:"updatedAt"`
	LastSeenAt httpx.Time `json:"lastSeenAt"`
}

// Session is the Session schema: a session with its account.
type Session struct {
	Session SessionInfo `json:"session"`
	User    AuthUser    `json:"user"`
}

// Session shapes a session for the wire (getSession, and every sign-in
// that answers with one).
func (s *Service) Session(ctx context.Context, data *auth.SessionData) (Session, error) {
	user, err := s.AuthUser(ctx, &data.User, data.EffectivePerms())
	if err != nil {
		return Session{}, err
	}
	return Session{
		Session: SessionInfo{
			ID:         data.Session.ID,
			UserID:     data.Session.UserID,
			ExpiresAt:  httpx.Time(data.Session.ExpiresAt),
			CreatedAt:  httpx.Time(data.Session.CreatedAt),
			UpdatedAt:  httpx.Time(data.Session.UpdatedAt),
			LastSeenAt: httpx.Time(data.Session.LastSeenAt),
		},
		User: user,
	}, nil
}

// AccountRecovery is the AccountRecovery schema.
type AccountRecovery struct {
	Session     Session        `json:"session"`
	RecoveryKey NewRecoveryKey `json:"recoveryKey"`
}

// DisableMeResponse is the DisableMeResponse schema.
type DisableMeResponse struct {
	DisabledAt httpx.Time `json:"disabledAt"`
}

// AuthSessionSummary is the AuthSessionSummary schema: one of the user's
// sessions in the session list. The raw User-Agent, token hash and user id
// are left out.
type AuthSessionSummary struct {
	ID          string     `json:"id"`
	Current     bool       `json:"current"`
	ClientKind  string     `json:"clientKind"`
	Permissions []string   `json:"permissions"`
	DeviceName  *string    `json:"deviceName"`
	Browser     *string    `json:"browser"`
	OS          *string    `json:"os"`
	IPAddress   *string    `json:"ipAddress"`
	CreatedAt   httpx.Time `json:"createdAt"`
	LastSeenAt  httpx.Time `json:"lastSeenAt"`
	ExpiresAt   httpx.Time `json:"expiresAt"`
}

// SessionSummaries shapes the list auth.Sessions.ListForUser returns.
func SessionSummaries(sessions []auth.Session, currentID string) []AuthSessionSummary {
	out := make([]AuthSessionSummary, len(sessions))
	for i := range sessions {
		row := &sessions[i]
		ua := ""
		if row.UserAgent != nil {
			ua = *row.UserAgent
		}
		browser, os := SessionClientLabel(ua)
		perms := row.Permissions
		if perms == nil {
			perms = []string{}
		}
		out[i] = AuthSessionSummary{
			ID:          row.ID,
			Current:     row.ID == currentID,
			ClientKind:  row.ClientKind,
			Permissions: perms,
			DeviceName:  row.DeviceName,
			Browser:     browser,
			OS:          os,
			IPAddress:   row.IPAddress,
			CreatedAt:   httpx.Time(row.CreatedAt),
			LastSeenAt:  httpx.Time(row.LastSeenAt),
			ExpiresAt:   httpx.Time(row.ExpiresAt),
		}
	}
	return out
}

type uaPattern struct {
	name string
	re   *regexp.Regexp
}

// Order matters: Edge and Opera also send "Chrome/", Chrome also sends
// "Safari/", and iOS and Android also name the OS they imitate.
var (
	browserPatterns = []uaPattern{
		{"Edge", regexp.MustCompile(`\bEdg(?:e|A|iOS)?/`)},
		{"Opera", regexp.MustCompile(`\b(?:OPR|OPiOS)/|\bOpera\b`)},
		{"Firefox", regexp.MustCompile(`\b(?:Firefox|FxiOS)/`)},
		{"Chrome", regexp.MustCompile(`\b(?:Chrome|CriOS)/`)},
		{"Safari", regexp.MustCompile(`\bAppleWebKit/.*\bSafari/`)},
	}
	osPatterns = []uaPattern{
		{"iOS", regexp.MustCompile(`\b(?:iPhone|iPad|iPod)\b`)},
		{"Android", regexp.MustCompile(`\bAndroid\b`)},
		{"ChromeOS", regexp.MustCompile(`\bCrOS\b`)},
		{"Windows", regexp.MustCompile(`\bWindows\b`)},
		{"macOS", regexp.MustCompile(`\bMacintosh\b|\bMac OS X\b`)},
		{"Linux", regexp.MustCompile(`\bLinux\b`)},
	}
)

func firstMatch(patterns []uaPattern, userAgent string) *string {
	for i := range patterns {
		if patterns[i].re.MatchString(userAgent) {
			return &patterns[i].name
		}
	}
	return nil
}

// SessionClientLabel names the browser and OS behind a stored User-Agent
// for the session list. Only the major families are recognised; anything
// else stays nil rather than guessing. Display only: never use the result
// for access decisions.
func SessionClientLabel(userAgent string) (browser, os *string) {
	if userAgent == "" {
		return nil, nil
	}
	return firstMatch(browserPatterns, userAgent), firstMatch(osPatterns, userAgent)
}

// PublicOIDCConfig is the PublicOidcConfig schema.
type PublicOIDCConfig struct {
	DisplayName string `json:"displayName"`
	AllowSignUp bool   `json:"allowSignUp"`
}

// PublicAuthConfig is the PublicAuthConfig schema.
type PublicAuthConfig struct {
	SetupRequired       bool               `json:"setupRequired"`
	OpenRegistrations   bool               `json:"openRegistrations"`
	PasskeyEnabled      bool               `json:"passkeyEnabled"`
	RequireAuthToBrowse bool               `json:"requireAuthToBrowse"`
	OIDC                *PublicOIDCConfig  `json:"oidc"`
	LoginSplash         config.LoginSplash `json:"loginSplash"`
}

// PublicAuthConfig is the single source of the public sign-in
// configuration, served by getPublicAuthConfig and inlined into the app
// shell, so the two can never drift.
func (s *Service) PublicAuthConfig() PublicAuthConfig {
	appearance := s.settings.Appearance()
	out := PublicAuthConfig{
		SetupRequired:       s.SetupRequired(),
		OpenRegistrations:   s.settings.OpenRegistrations(),
		PasskeyEnabled:      s.settings.PasskeyEnabled(),
		RequireAuthToBrowse: s.settings.RequireAuthToBrowse(),
		LoginSplash:         appearance.LoginSplash,
	}
	if s.settings.OIDCUsable() {
		oidc := s.settings.OIDC()
		out.OIDC = &PublicOIDCConfig{DisplayName: oidc.DisplayName, AllowSignUp: oidc.AllowSignUp}
	}
	return out
}
