package config

import (
	"context"
	"regexp"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/zekurio/alloy/server/internal/httpx"
)

// SecretSource says where the OIDC client secret in use comes from. The
// empty value means there is none and encodes as null.
type SecretSource string

const (
	SecretNone            SecretSource = ""
	SecretFromEnvironment SecretSource = "environment"
	SecretFromSettings    SecretSource = "settings"
)

func (s SecretSource) MarshalJSON() ([]byte, error) {
	if s == SecretNone {
		return []byte("null"), nil
	}
	return marshalJSON(string(s)), nil
}

// AdminOIDC is the provider as admins see it: the settings plus where the
// secret comes from. The secret itself never leaves the server.
type AdminOIDC struct {
	OIDC
	ClientSecretSource SecretSource `json:"clientSecretSource"`
}

// AdminSettings is the editable part of the admin response. The effective
// settings and their defaults have exactly the same shape.
type AdminSettings struct {
	Auth
	OIDC               AdminOIDC          `json:"oidc"`
	Limits             Limits             `json:"limits"`
	UploadLimits       UploadLimits       `json:"uploadLimits"`
	Appearance         Appearance         `json:"appearance"`
	Transcoding        Transcoding        `json:"transcoding"`
	GameIdentification GameIdentification `json:"gameIdentification"`
}

// AdminConfig is the getAdminConfig response, and the response of every
// admin config save.
type AdminConfig struct {
	AdminSettings
	Storage     Storage       `json:"storage"`
	Defaults    AdminSettings `json:"defaults"`
	AuthBaseURL string        `json:"authBaseURL"`
}

// AdminConfig builds the admin view of the current settings.
func (s *Store) AdminConfig() AdminConfig {
	return s.adminConfig(s.current())
}

func (s *Store) adminConfig(snap *snapshot) AdminConfig {
	defaultSource := SecretNone
	if s.envSecret != "" {
		defaultSource = SecretFromEnvironment
	}
	source := defaultSource
	if snap.savedSecret != "" {
		source = SecretFromSettings
	}
	return AdminConfig{
		AdminSettings: adminSettings(snap.values, source),
		Defaults:      adminSettings(s.defaults, defaultSource),
		Storage:       s.storage,
		AuthBaseURL:   s.authBaseURL,
	}
}

func adminSettings(values Values, source SecretSource) AdminSettings {
	v := values.Clone()
	return AdminSettings{
		Auth:               v.Auth,
		OIDC:               AdminOIDC{OIDC: v.OIDC, ClientSecretSource: source},
		Limits:             v.Limits,
		UploadLimits:       v.UploadLimits,
		Appearance:         v.Appearance,
		Transcoding:        v.Transcoding,
		GameIdentification: v.GameIdentification,
	}
}

// --- hooks ---------------------------------------------------------------

// SignInMethods is the sign-in state a save would leave behind.
type SignInMethods struct {
	PasskeyEnabled bool
	// OIDCUsable is true when the provider is enabled and has a client
	// secret.
	OIDCUsable bool
}

// LockoutCheck vets the sign-in state a sign-in settings or OIDC save would
// leave behind, before anything is written. The store has already refused a
// state with no sign-in method at all; the check must refuse one where no
// active admin could still sign in, by returning AdminSignInMethodRequired
// (or any error, which aborts the save and is returned as is).
//
// The caller holds the admin-access lock around the whole save so the check
// cannot interleave with role and status changes. The check may read the
// store but must not save config.
type LockoutCheck func(ctx context.Context, next SignInMethods) error

// TranscodingHook runs inside the transaction that saves the transcoding
// settings, with the settings as they will be after the save. The media
// pipeline bumps its encode generation here, so new clips and the re-encode
// backlog follow the saved ladder atomically with the config. An error rolls
// the save back and is returned as is.
type TranscodingHook func(ctx context.Context, tx pgx.Tx, next Transcoding) error

// SignInMethodRequired is the 409 for a save that would leave no sign-in
// method.
func SignInMethodRequired() *httpx.Error {
	return httpx.Conflict("Keep at least one sign-in method enabled.").WithCode("sign_in_method_required")
}

// AdminSignInMethodRequired is the 409 a LockoutCheck returns when no active
// admin would keep a usable sign-in method.
func AdminSignInMethodRequired() *httpx.Error {
	return httpx.Conflict("Keep at least one active admin sign-in method before disabling passkeys or single sign-on.").
		WithCode("admin_sign_in_method_required")
}

func (s *Store) checkSignIn(ctx context.Context, next SignInMethods, check LockoutCheck) error {
	if !next.PasskeyEnabled && !next.OIDCUsable {
		return SignInMethodRequired()
	}
	if check != nil {
		return check(ctx, next)
	}
	return nil
}

// --- requests ------------------------------------------------------------

// Request bodies only shape the input. Each section's own rules validate
// the merged result, so cross-field rules see the section as it would be
// saved.

const requestBody = "request body"

// take copies a present field into dst. null is refused: none of these
// fields is nullable.
func take[T any](is *issues, path string, field httpx.Optional[T], dst *T) {
	if !field.Set {
		return
	}
	if field.Null {
		is.add(path, "Must not be null")
		return
	}
	*dst = field.Value
}

func checkRequest(next sectionValue, is issues) error {
	next.normalizeAndValidate(&is)
	if len(is) == 0 {
		return nil
	}
	return httpx.ValidationFailed(requestBody, is...)
}

// UploadLimitsRequest is the replaceAdminUploadLimits body.
type UploadLimitsRequest struct {
	ScreenshotMaxBytes  httpx.Optional[int64] `json:"screenshotMaxBytes"`
	ScreenshotMaxPixels httpx.Optional[int64] `json:"screenshotMaxPixels"`
	AvatarMaxBytes      httpx.Optional[int64] `json:"avatarMaxBytes"`
	BannerMaxBytes      httpx.Optional[int64] `json:"bannerMaxBytes"`
	GameAssetMaxBytes   httpx.Optional[int64] `json:"gameAssetMaxBytes"`
}

// ReplaceUploadLimits lays the body over the defaults, so a field left out
// goes back to its default, and saves the result.
func (s *Store) ReplaceUploadLimits(ctx context.Context, req UploadLimitsRequest) (AdminConfig, error) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	var is issues
	next := s.defaults.UploadLimits
	take(&is, "screenshotMaxBytes", req.ScreenshotMaxBytes, &next.ScreenshotMaxBytes)
	take(&is, "screenshotMaxPixels", req.ScreenshotMaxPixels, &next.ScreenshotMaxPixels)
	take(&is, "avatarMaxBytes", req.AvatarMaxBytes, &next.AvatarMaxBytes)
	take(&is, "bannerMaxBytes", req.BannerMaxBytes, &next.BannerMaxBytes)
	take(&is, "gameAssetMaxBytes", req.GameAssetMaxBytes, &next.GameAssetMaxBytes)
	if err := checkRequest(&next, is); err != nil {
		return AdminConfig{}, err
	}
	return s.commit(ctx, SectionUploadLimits, next, nil, nil)
}

// LimitsRequest is the replaceAdminLimits body.
type LimitsRequest struct {
	// DefaultStorageQuotaBytes: null means unlimited; absent resets it.
	DefaultStorageQuotaBytes httpx.Optional[int64] `json:"defaultStorageQuotaBytes"`
	UploadTTLSec             httpx.Optional[int]   `json:"uploadTtlSec"`
}

// ReplaceLimits lays the body over the defaults and saves the result.
func (s *Store) ReplaceLimits(ctx context.Context, req LimitsRequest) (AdminConfig, error) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	var is issues
	next := s.defaults.Limits.Clone()
	if req.DefaultStorageQuotaBytes.Set {
		next.DefaultStorageQuotaBytes = req.DefaultStorageQuotaBytes.Ptr()
	}
	take(&is, "uploadTtlSec", req.UploadTTLSec, &next.UploadTTLSec)
	if err := checkRequest(&next, is); err != nil {
		return AdminConfig{}, err
	}
	return s.commit(ctx, SectionLimits, next, nil, nil)
}

// AuthRequest is the updateAdminAuthConfig body.
type AuthRequest struct {
	OpenRegistrations   httpx.Optional[bool] `json:"openRegistrations"`
	PasskeyEnabled      httpx.Optional[bool] `json:"passkeyEnabled"`
	RequireAuthToBrowse httpx.Optional[bool] `json:"requireAuthToBrowse"`
}

// UpdateAuth lays the body over the current sign-in settings, runs the
// lockout checks against the result (on every save, also one that does not
// touch passkeys), and saves it. The caller holds the admin-access lock.
func (s *Store) UpdateAuth(ctx context.Context, req AuthRequest, lockout LockoutCheck) (AdminConfig, error) {
	if !req.OpenRegistrations.Set && !req.PasskeyEnabled.Set && !req.RequireAuthToBrowse.Set {
		return AdminConfig{}, httpx.ValidationFailed(requestBody, httpx.Issue{Message: "No updates provided"})
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	var is issues
	next := s.current().values.Auth
	take(&is, "openRegistrations", req.OpenRegistrations, &next.OpenRegistrations)
	take(&is, "passkeyEnabled", req.PasskeyEnabled, &next.PasskeyEnabled)
	take(&is, "requireAuthToBrowse", req.RequireAuthToBrowse, &next.RequireAuthToBrowse)
	if err := checkRequest(&next, is); err != nil {
		return AdminConfig{}, err
	}
	methods := SignInMethods{PasskeyEnabled: next.PasskeyEnabled, OIDCUsable: s.OIDCUsable()}
	if err := s.checkSignIn(ctx, methods, lockout); err != nil {
		return AdminConfig{}, err
	}
	return s.commit(ctx, SectionAuth, next, nil, nil)
}

// OIDCRequest is the replaceAdminOidcConfig body. Auth params are left out
// on purpose: a merged map could never drop a key the environment sets, so
// ALLOY_OIDC_AUTH_PARAMS alone owns them.
type OIDCRequest struct {
	Enabled          httpx.Optional[bool]     `json:"enabled"`
	DisplayName      httpx.Optional[string]   `json:"displayName"`
	ClientID         httpx.Optional[string]   `json:"clientId"`
	IssuerURL        httpx.Optional[string]   `json:"issuerUrl"`
	AuthorizationURL httpx.Optional[string]   `json:"authorizationUrl"`
	TokenURL         httpx.Optional[string]   `json:"tokenUrl"`
	UserInfoURL      httpx.Optional[string]   `json:"userInfoUrl"`
	Scopes           httpx.Optional[[]string] `json:"scopes"`
	AllowSignUp      httpx.Optional[bool]     `json:"allowSignUp"`
	ManageUsernames  httpx.Optional[bool]     `json:"manageUsernames"`
	PKCE             httpx.Optional[bool]     `json:"pkce"`
	TokenAuthMethod  httpx.Optional[string]   `json:"tokenAuthMethod"`
	FetchUserInfo    httpx.Optional[bool]     `json:"fetchUserInfo"`
	UIDClaim         httpx.Optional[string]   `json:"uidClaim"`
	UsernameClaim    httpx.Optional[string]   `json:"usernameClaim"`
	AvatarClaim      httpx.Optional[string]   `json:"avatarClaim"`
	QuotaClaim       httpx.Optional[string]   `json:"quotaClaim"`
	RoleClaim        httpx.Optional[string]   `json:"roleClaim"`
	// ClientSecret is write-only. Absent, empty or blank keeps the saved
	// secret, like an untouched password field; a string saves it; null drops
	// the saved one so the environment's applies again.
	ClientSecret httpx.Optional[string] `json:"clientSecret"`
}

// ReplaceOIDC lays the body over the default provider, so every field left
// out goes back to its default, runs the lockout checks with the current
// passkey setting and the new provider, and saves the provider and its
// secret together. The caller holds the admin-access lock.
func (s *Store) ReplaceOIDC(ctx context.Context, req OIDCRequest, lockout LockoutCheck) (AdminConfig, error) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	var is issues
	next := s.defaults.OIDC.Clone()
	take(&is, "enabled", req.Enabled, &next.Enabled)
	take(&is, "displayName", req.DisplayName, &next.DisplayName)
	take(&is, "clientId", req.ClientID, &next.ClientID)
	// A URL sent as "" is invalid, even though unset URLs are stored as "".
	takeURL := func(path string, field httpx.Optional[string], dst *string) {
		if field.Set && !field.Null && !isURI(field.Value) {
			is.add(path, "Expected a URL")
			return
		}
		take(&is, path, field, dst)
	}
	takeURL("issuerUrl", req.IssuerURL, &next.IssuerURL)
	takeURL("authorizationUrl", req.AuthorizationURL, &next.AuthorizationURL)
	takeURL("tokenUrl", req.TokenURL, &next.TokenURL)
	takeURL("userInfoUrl", req.UserInfoURL, &next.UserInfoURL)
	req.Scopes.Value = slices.Clone(req.Scopes.Value)
	take(&is, "scopes", req.Scopes, &next.Scopes)
	take(&is, "allowSignUp", req.AllowSignUp, &next.AllowSignUp)
	take(&is, "manageUsernames", req.ManageUsernames, &next.ManageUsernames)
	take(&is, "pkce", req.PKCE, &next.PKCE)
	take(&is, "tokenAuthMethod", req.TokenAuthMethod, &next.TokenAuthMethod)
	take(&is, "fetchUserInfo", req.FetchUserInfo, &next.FetchUserInfo)
	take(&is, "uidClaim", req.UIDClaim, &next.UIDClaim)
	take(&is, "usernameClaim", req.UsernameClaim, &next.UsernameClaim)
	take(&is, "avatarClaim", req.AvatarClaim, &next.AvatarClaim)
	take(&is, "quotaClaim", req.QuotaClaim, &next.QuotaClaim)
	take(&is, "roleClaim", req.RoleClaim, &next.RoleClaim)
	if err := checkRequest(&next, is); err != nil {
		return AdminConfig{}, err
	}

	saved := s.savedSecretAfter(req.ClientSecret)
	methods := SignInMethods{
		PasskeyEnabled: s.PasskeyEnabled(),
		OIDCUsable:     next.Enabled && (saved != "" || s.envSecret != ""),
	}
	if err := s.checkSignIn(ctx, methods, lockout); err != nil {
		return AdminConfig{}, err
	}
	// A saved secret equal to the environment's is no override, like any
	// other default value.
	if saved == s.envSecret {
		saved = ""
	}
	return s.commit(ctx, SectionOIDC, next, &saved, nil)
}

// savedSecretAfter is the saved secret a change leaves, "" for none.
func (s *Store) savedSecretAfter(change httpx.Optional[string]) string {
	switch {
	case change.Null:
		return ""
	case !change.Set || strings.TrimSpace(change.Value) == "":
		return s.current().savedSecret
	default:
		return strings.TrimSpace(change.Value)
	}
}

// AppearanceRequest is the updateAdminAppearanceConfig body.
type AppearanceRequest struct {
	LoginSplash  httpx.Optional[LoginSplashPatch]  `json:"loginSplash"`
	AccentColors httpx.Optional[AccentColorsPatch] `json:"accentColors"`
}

// LoginSplashPatch is the loginSplash part of AppearanceRequest.
type LoginSplashPatch struct {
	Enabled       httpx.Optional[bool]    `json:"enabled"`
	BlurPx        httpx.Optional[float64] `json:"blurPx"`
	DarkenOpacity httpx.Optional[float64] `json:"darkenOpacity"`
}

// AccentColorsPatch is the accentColors part of AppearanceRequest. A color
// is #rrggbb in any case with surrounding whitespace, stored lowercase; null
// selects Alloy's own accent (itself a saved value when the environment sets
// an accent).
type AccentColorsPatch struct {
	Light httpx.Optional[string] `json:"light"`
	Dark  httpx.Optional[string] `json:"dark"`
}

var accentPattern = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

// UpdateAppearance lays the body over the current appearance (nested objects
// merge key by key) and saves the result. An empty body changes nothing.
func (s *Store) UpdateAppearance(ctx context.Context, req AppearanceRequest) (AdminConfig, error) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	var is issues
	next := s.current().values.Appearance.Clone()
	if req.LoginSplash.Null {
		is.add("loginSplash", "Must not be null")
	} else if req.LoginSplash.Set {
		patch := req.LoginSplash.Value
		take(&is, "loginSplash.enabled", patch.Enabled, &next.LoginSplash.Enabled)
		take(&is, "loginSplash.blurPx", patch.BlurPx, &next.LoginSplash.BlurPx)
		take(&is, "loginSplash.darkenOpacity", patch.DarkenOpacity, &next.LoginSplash.DarkenOpacity)
	}
	if req.AccentColors.Null {
		is.add("accentColors", "Must not be null")
	} else if req.AccentColors.Set {
		patch := req.AccentColors.Value
		applyAccent(&is, "accentColors.light", patch.Light, &next.AccentColors.Light)
		applyAccent(&is, "accentColors.dark", patch.Dark, &next.AccentColors.Dark)
	}
	if err := checkRequest(&next, is); err != nil {
		return AdminConfig{}, err
	}
	return s.commit(ctx, SectionAppearance, next, nil, nil)
}

func applyAccent(is *issues, path string, field httpx.Optional[string], dst **string) {
	switch {
	case !field.Set:
	case field.Null:
		*dst = nil
	default:
		value := strings.TrimSpace(field.Value)
		if !accentPattern.MatchString(value) {
			is.add(path, "Expected a #rrggbb color")
			return
		}
		value = strings.ToLower(value)
		*dst = &value
	}
}

// TranscodingRequest is the updateAdminTranscodingConfig body.
type TranscodingRequest struct {
	VideoCodec           httpx.Optional[string] `json:"videoCodec"`
	HardwareAcceleration httpx.Optional[string] `json:"hardwareAcceleration"`
	// VAAPIDevice is trimmed; blank becomes the default render node.
	VAAPIDevice      httpx.Optional[string] `json:"vaapiDevice"`
	Quality          httpx.Optional[int]    `json:"quality"`
	AudioBitrateKbps httpx.Optional[int]    `json:"audioBitrateKbps"`
	// Tiers replaces the whole ladder; arrays never merge.
	Tiers httpx.Optional[[]RenditionTier] `json:"tiers"`
}

// UpdateTranscoding lays the body over the current settings and saves the
// result, running hook in the same transaction. Ladder rules (distinct
// tiers, at most one link preview tier) span the merged config, so they are
// checked on the merged section. An empty body changes nothing but still
// runs the hook.
func (s *Store) UpdateTranscoding(ctx context.Context, req TranscodingRequest, hook TranscodingHook) (AdminConfig, error) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	var is issues
	next := s.current().values.Transcoding.Clone()
	take(&is, "videoCodec", req.VideoCodec, &next.VideoCodec)
	take(&is, "hardwareAcceleration", req.HardwareAcceleration, &next.HardwareAcceleration)
	take(&is, "vaapiDevice", req.VAAPIDevice, &next.VAAPIDevice)
	take(&is, "quality", req.Quality, &next.Quality)
	take(&is, "audioBitrateKbps", req.AudioBitrateKbps, &next.AudioBitrateKbps)
	take(&is, "tiers", req.Tiers, &next.Tiers)
	// The request owns its slice; the snapshot must not share it.
	next = next.Clone()
	if err := checkRequest(&next, is); err != nil {
		return AdminConfig{}, err
	}
	var extra func(tx pgx.Tx, resolved Values) error
	if hook != nil {
		extra = func(tx pgx.Tx, resolved Values) error {
			return hook(ctx, tx, resolved.Transcoding.Clone())
		}
	}
	return s.commit(ctx, SectionTranscoding, next, nil, extra)
}

// GameIdentificationRequest is the updateAdminGameIdentificationConfig body.
type GameIdentificationRequest struct {
	Enabled httpx.Optional[bool] `json:"enabled"`
	// URL is trimmed and loses its trailing slash; null or blank removes it
	// (itself a saved value when the environment sets a URL).
	URL httpx.Optional[string] `json:"url"`
	// Model is trimmed.
	Model httpx.Optional[string] `json:"model"`
}

// UpdateGameIdentification lays the body over the current classifier
// settings and saves the result. Readers see it from their next read on;
// nothing is sent to the classifier.
func (s *Store) UpdateGameIdentification(ctx context.Context, req GameIdentificationRequest) (AdminConfig, error) {
	if !req.Enabled.Set && !req.URL.Set && !req.Model.Set {
		return AdminConfig{}, httpx.ValidationFailed(requestBody, httpx.Issue{Message: "No updates provided"})
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	var is issues
	next := s.current().values.GameIdentification.Clone()
	take(&is, "enabled", req.Enabled, &next.Enabled)
	if req.URL.Set {
		next.URL = req.URL.Ptr()
	}
	take(&is, "model", req.Model, &next.Model)
	if err := checkRequest(&next, is); err != nil {
		return AdminConfig{}, err
	}
	return s.commit(ctx, SectionGameIdentification, next, nil, nil)
}

// commit saves a validated section and returns the admin view of the
// result. The caller holds writeMu.
func (s *Store) commit(ctx context.Context, section Section, value any, secret *string, extra func(pgx.Tx, Values) error) (AdminConfig, error) {
	if err := s.save(ctx, section, value, secret, extra); err != nil {
		return AdminConfig{}, err
	}
	return s.adminConfig(s.current()), nil
}
