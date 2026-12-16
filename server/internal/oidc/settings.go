// Package oidc is Alloy's OpenID Connect relying party: provider discovery,
// the authorization request, the code exchange with ID token and userinfo
// validation, turning claims into a sign-in profile, and the guarded fetch
// of the provider's avatar. It holds no HTTP handlers, cookies or database
// code; internal/auth builds the sign-in and link flows on top of it.
//
// The checks and failure messages are those of openid-client (oauth4webapi
// underneath), so the error vocabulary in the oauth_error redirect parameter
// does not change under clients.
package oidc

import (
	"strings"
)

// TokenAuthMethod is how the client authenticates at the token endpoint
// (spec schema OidcTokenAuthMethod).
type TokenAuthMethod string

const (
	ClientSecretPost  TokenAuthMethod = "client_secret_post"
	ClientSecretBasic TokenAuthMethod = "client_secret_basic"
)

// ProviderID is the provider_id of every linked OIDC account and the last
// segment of the callback path.
const ProviderID = "oidc"

// CallbackPath is the redirect URI path admins register with their identity
// provider.
const CallbackPath = "/api/v1/auth/oauth/callback/" + ProviderID

// Built-in claim defaults.
const (
	DefaultUIDClaim      = "sub"
	DefaultUsernameClaim = "preferred_username"
	DefaultAvatarClaim   = "picture"
	DefaultQuotaClaim    = "alloy_quota"
	DefaultGroupsClaim   = "alloy_groups"
	// LegacyRoleClaim set a user's role before permission groups. Its values
	// "admin" and "user" match the built-in groups, so a provider set up for
	// it keeps working while the groups claim is left at its default.
	LegacyRoleClaim = "alloy_role"
)

// CallbackURL is the redirect URI for a server reachable at publicServerURL
// (PUBLIC_SERVER_URL, without a trailing slash).
func CallbackURL(publicServerURL string) string {
	return publicServerURL + CallbackPath
}

// Settings is the provider configuration the client needs: the admin OIDC
// config (AdminOidcConfig in the spec) minus the fields only the flows read
// (enabled, displayName, allowSignUp, manageUsernames), plus the client
// secret and the redirect URI.
type Settings struct {
	ClientID     string
	ClientSecret string

	// IssuerURL is the issuer or the full URL of its discovery document.
	// When set, the endpoints below are discovered and the explicit ones are
	// ignored (except UserInfoURL for providers without the openid scope).
	IssuerURL        string
	AuthorizationURL string
	TokenURL         string
	UserInfoURL      string

	Scopes          []string
	PKCE            bool
	TokenAuthMethod TokenAuthMethod
	// FetchUserInfo calls the userinfo endpoint after the token exchange.
	FetchUserInfo bool
	// AuthParams are extra authorization request parameters.
	AuthParams map[string]string

	UIDClaim      string
	UsernameClaim string
	AvatarClaim   string
	QuotaClaim    string
	GroupsClaim   string

	// RedirectURI is CallbackURL(PUBLIC_SERVER_URL).
	RedirectURI string
}

// scope is the space-joined scope parameter.
func (s *Settings) scope() string { return strings.Join(s.Scopes, " ") }

// usesOpenID reports whether the openid scope is requested, which decides
// between the OpenID userinfo request and the plain OAuth one.
func (s *Settings) usesOpenID() bool {
	for _, scope := range strings.Fields(s.scope()) {
		if scope == "openid" {
			return true
		}
	}
	return false
}

// providerKey identifies the settings that shape discovery and client
// authentication. Changing any of them drops the discovered metadata; the
// other settings are read per request and need no rediscovery.
func (s *Settings) providerKey() string {
	return strings.Join([]string{
		s.AuthorizationURL, s.ClientID, s.ClientSecret, s.IssuerURL,
		string(s.TokenAuthMethod), s.TokenURL, s.UserInfoURL,
	}, "\x00")
}

func orDefault(value, fallback string) string {
	if value == "" {
		return fallback
	}
	return value
}
