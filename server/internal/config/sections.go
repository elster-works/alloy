// Package config holds the admin-editable settings: sign-in options, the
// OIDC provider, appearance, limits, upload limits, transcoding and game
// identification.
//
// Every setting resolves in three layers: a built-in value, then the
// FUNKBILD_* environment variable when it is set, then the value an admin saved
// in the instance_setting table. Only saved values that differ from the
// first two layers (the "defaults") are stored, so saving a default hands
// the setting back to the environment.
//
// Reads go through *Store, which keeps the resolved settings in an immutable
// snapshot behind an atomic pointer: a read is a pointer load and a copy, with
// no query and no lock.
package config

import (
	"crypto/sha256"
	"encoding/hex"
	"maps"
	"slices"
)

// Section names one group of settings. It is also the instance_setting key
// that holds the group's saved values.
type Section string

const (
	SectionAuth               Section = "auth"
	SectionOIDC               Section = "oidc"
	SectionAppearance         Section = "appearance"
	SectionTranscoding        Section = "transcoding"
	SectionUploadLimits       Section = "uploadLimits"
	SectionLimits             Section = "limits"
	SectionGameIdentification Section = "gameIdentification"
)

// Sections lists every section in load order.
var Sections = []Section{
	SectionAuth, SectionOIDC, SectionAppearance,
	SectionTranscoding, SectionUploadLimits, SectionLimits,
	SectionGameIdentification,
}

// Auth holds the sign-in settings.
type Auth struct {
	// OpenRegistrations lets anyone sign up with a passkey. Single sign-on
	// decides for itself with OIDC.AllowSignUp.
	OpenRegistrations   bool `json:"openRegistrations"`
	PasskeyEnabled      bool `json:"passkeyEnabled"`
	RequireAuthToBrowse bool `json:"requireAuthToBrowse"`
}

// Token endpoint authentication methods.
const (
	TokenAuthClientSecretPost  = "client_secret_post"
	TokenAuthClientSecretBasic = "client_secret_basic"
)

// OIDC is the OpenID Connect provider. The client secret is not part of it,
// so no config read path can serialize one by accident; see
// Store.OIDCClientSecret.
type OIDC struct {
	Enabled     bool   `json:"enabled"`
	DisplayName string `json:"displayName"`
	ClientID    string `json:"clientId"`
	// The endpoint URLs are empty when unset and then omitted from JSON, as
	// the spec requires. IssuerURL may be the full URL of the discovery
	// document.
	IssuerURL        string   `json:"issuerUrl,omitempty"`
	AuthorizationURL string   `json:"authorizationUrl,omitempty"`
	TokenURL         string   `json:"tokenUrl,omitempty"`
	UserInfoURL      string   `json:"userInfoUrl,omitempty"`
	Scopes           []string `json:"scopes"`
	// AllowSignUp creates an account on the first sign-in of an unlinked
	// identity.
	AllowSignUp bool `json:"allowSignUp"`
	// ManageUsernames sets linked users' usernames from the username claim on
	// every sign-in and stops them changing it. Off by default so turning on
	// SSO never renames anyone.
	ManageUsernames bool `json:"manageUsernames"`
	// ManageGroups syncs linked users' permission groups from the groups claim
	// on every sign-in. Off by default so turning on SSO never overwrites
	// manually assigned groups.
	ManageGroups bool `json:"manageGroups"`
	// ManageQuotas syncs linked users' per-user storage quota override from
	// the quota claim on every sign-in. Off by default so turning on SSO never
	// overwrites manually assigned quotas.
	ManageQuotas    bool   `json:"manageQuotas"`
	PKCE            bool   `json:"pkce"`
	TokenAuthMethod string `json:"tokenAuthMethod"`
	FetchUserInfo   bool   `json:"fetchUserInfo"`
	// AuthParams are extra authorization request parameters. Only
	// FUNKBILD_OIDC_AUTH_PARAMS sets them.
	AuthParams    map[string]string `json:"authParams"`
	UIDClaim      string            `json:"uidClaim"`
	UsernameClaim string            `json:"usernameClaim"`
	AvatarClaim   string            `json:"avatarClaim"`
	QuotaClaim    string            `json:"quotaClaim"`
	GroupsClaim   string            `json:"groupsClaim"`
}

// Clone returns a deep copy.
func (o OIDC) Clone() OIDC {
	o.Scopes = slices.Clone(o.Scopes)
	o.AuthParams = maps.Clone(o.AuthParams)
	if o.AuthParams == nil {
		o.AuthParams = map[string]string{}
	}
	return o
}

// LoginSplash is the login page backdrop that rotates through public clips.
type LoginSplash struct {
	Enabled       bool    `json:"enabled"`
	BlurPx        float64 `json:"blurPx"`
	DarkenOpacity float64 `json:"darkenOpacity"`
}

// Appearance is the server-wide appearance.
type Appearance struct {
	LoginSplash LoginSplash `json:"loginSplash"`
}

// Video codecs and hardware accelerations the encoder supports.
const (
	CodecH264 = "h264"
	CodecHEVC = "hevc"
	CodecAV1  = "av1"

	HWAccelNone         = "none"
	HWAccelNVENC        = "nvenc"
	HWAccelQSV          = "qsv"
	HWAccelVAAPI        = "vaapi"
	HWAccelVideoToolbox = "videotoolbox"

	DefaultVAAPIDevice = "/dev/dri/renderD128"
)

// RenditionTier is one rung of the encoding ladder. Codec, HDR and OG are
// optional and omitted from JSON when unset, never null: the tier JSON feeds
// the media config signature, and a field that appeared as null would change
// the signature and re-encode every clip. OG is a pointer because an explicit
// false is a different signature from an absent flag.
type RenditionTier struct {
	Height      int    `json:"height"`
	MaxFps      int    `json:"maxFps"`
	MaxrateKbps int    `json:"maxrateKbps"`
	Codec       string `json:"codec,omitempty"`
	OG          *bool  `json:"og,omitempty"`
	HDR         bool   `json:"hdr,omitempty"`
}

// IsOG reports whether the tier powers link previews.
func (t RenditionTier) IsOG() bool { return t.OG != nil && *t.OG }

// Transcoding is how the media pipeline encodes new clips. Every tier at or
// below the source's height encodes; taller tiers are skipped. VideoCodec is
// the default codec of every tier; a tier may override it. Quality is a
// CRF-scale value (lower is better) mapped to the matching rate-control knob
// of hardware encoders. Audio is always stereo AAC; only its bitrate is
// configurable.
type Transcoding struct {
	VideoCodec           string          `json:"videoCodec"`
	HardwareAcceleration string          `json:"hardwareAcceleration"`
	VAAPIDevice          string          `json:"vaapiDevice"`
	Quality              int             `json:"quality"`
	AudioBitrateKbps     int             `json:"audioBitrateKbps"`
	Tiers                []RenditionTier `json:"tiers"`
}

// Clone returns a deep copy.
func (t Transcoding) Clone() Transcoding {
	t.Tiers = slices.Clone(t.Tiers)
	for i := range t.Tiers {
		t.Tiers[i].OG = clonePtr(t.Tiers[i].OG)
	}
	return t
}

// MediaSignature identifies the settings used to schedule a new encoding generation.
func (t Transcoding) MediaSignature() string {
	sum := sha256.Sum256(marshalJSON(t))
	return hex.EncodeToString(sum[:])[:24]
}

// UploadLimits bound the image uploads and screenshots.
type UploadLimits struct {
	ScreenshotMaxBytes  int64 `json:"screenshotMaxBytes"`
	ScreenshotMaxPixels int64 `json:"screenshotMaxPixels"`
	AvatarMaxBytes      int64 `json:"avatarMaxBytes"`
	BannerMaxBytes      int64 `json:"bannerMaxBytes"`
	GameAssetMaxBytes   int64 `json:"gameAssetMaxBytes"`
}

// Bounds on upload limits. They cap memory use even when an administrator
// raises a limit.
const (
	UploadMaxBytes  = 1 << 30
	UploadMaxPixels = 256_000_000
)

// Limits holds account and upload-ticket limits.
type Limits struct {
	// DefaultStorageQuotaBytes is the fallback quota when neither a user
	// override nor any of their permission groups sets one; nil is unlimited.
	DefaultStorageQuotaBytes *int64 `json:"defaultStorageQuotaBytes"`
	// UploadTTLSec is how long an upload ticket stays valid after it is
	// issued.
	UploadTTLSec int `json:"uploadTtlSec"`
}

// Clone returns a deep copy.
func (l Limits) Clone() Limits {
	l.DefaultStorageQuotaBytes = clonePtr(l.DefaultStorageQuotaBytes)
	return l
}

// Upload ticket lifetime bounds, and the largest integer a JSON client can
// represent exactly.
const (
	UploadTTLMinSec = 60
	UploadTTLMaxSec = 24 * 60 * 60
	maxSafeInteger  = 1<<53 - 1
)

// GameIdentification is where upload-time game suggestions come from: a
// funkbild-ml classifier and the model it is asked for.
type GameIdentification struct {
	// Enabled has no effect without a URL.
	Enabled bool `json:"enabled"`
	// URL is the classifier's base URL without a trailing slash; nil when
	// there is none, which encodes as null.
	URL *string `json:"url"`
	// Model is a Hugging Face repository (owner/name, optionally @revision)
	// the classifier downloads, or the plain name of a bundle placed in its
	// model directory by hand.
	Model string `json:"model"`
}

// Clone returns a deep copy.
func (g GameIdentification) Clone() GameIdentification {
	g.URL = clonePtr(g.URL)
	return g
}

// Active reports whether suggestions are on: the section is enabled and has
// a classifier URL. It says nothing about the classifier being reachable.
func (g GameIdentification) Active() bool { return g.Enabled && g.URL != nil }

// Values is every section, resolved.
type Values struct {
	Auth               Auth
	OIDC               OIDC
	Appearance         Appearance
	Transcoding        Transcoding
	UploadLimits       UploadLimits
	Limits             Limits
	GameIdentification GameIdentification
}

func (v *Values) section(section Section) sectionValue {
	switch section {
	case SectionAuth:
		return &v.Auth
	case SectionOIDC:
		return &v.OIDC
	case SectionAppearance:
		return &v.Appearance
	case SectionTranscoding:
		return &v.Transcoding
	case SectionUploadLimits:
		return &v.UploadLimits
	case SectionLimits:
		return &v.Limits
	case SectionGameIdentification:
		return &v.GameIdentification
	}
	panic("config: unknown section " + string(section))
}

func (values *Values) setSection(resolved sectionValue) {
	switch v := resolved.(type) {
	case *Auth:
		values.Auth = *v
	case *OIDC:
		values.OIDC = v.Clone()
	case *Appearance:
		values.Appearance = *v
	case *Transcoding:
		values.Transcoding = v.Clone()
	case *UploadLimits:
		values.UploadLimits = *v
	case *Limits:
		values.Limits = v.Clone()
	case *GameIdentification:
		values.GameIdentification = v.Clone()
	}
}

// Clone returns a deep copy.
func (v Values) Clone() Values {
	v.OIDC = v.OIDC.Clone()
	v.Transcoding = v.Transcoding.Clone()
	v.Limits = v.Limits.Clone()
	v.GameIdentification = v.GameIdentification.Clone()
	return v
}

// builtinValues are the values without any environment variable or saved
// setting.
func builtinValues() Values {
	og := true
	return Values{
		Auth: Auth{
			OpenRegistrations:   false,
			PasskeyEnabled:      true,
			RequireAuthToBrowse: true,
		},
		OIDC: OIDC{
			DisplayName:     "SSO",
			Scopes:          []string{"openid", "profile"},
			PKCE:            true,
			TokenAuthMethod: TokenAuthClientSecretPost,
			FetchUserInfo:   true,
			AuthParams:      map[string]string{},
			UIDClaim:        "sub",
			UsernameClaim:   "preferred_username",
			AvatarClaim:     "picture",
			QuotaClaim:      "funkbild_quota",
			GroupsClaim:     "funkbild_groups",
		},
		Appearance: Appearance{
			LoginSplash: LoginSplash{Enabled: false, BlurPx: 24, DarkenOpacity: 0.8},
		},
		Transcoding: Transcoding{
			VideoCodec:           CodecH264,
			HardwareAcceleration: HWAccelNone,
			VAAPIDevice:          DefaultVAAPIDevice,
			Quality:              22,
			AudioBitrateKbps:     128,
			Tiers: []RenditionTier{
				{Height: 1080, MaxFps: 60, MaxrateKbps: 8000, OG: &og},
				{Height: 720, MaxFps: 60, MaxrateKbps: 5000},
				{Height: 480, MaxFps: 30, MaxrateKbps: 2500},
			},
		},
		UploadLimits: UploadLimits{
			ScreenshotMaxBytes:  50 << 20,
			ScreenshotMaxPixels: 64_000_000,
			AvatarMaxBytes:      5 << 20,
			BannerMaxBytes:      10 << 20,
			GameAssetMaxBytes:   10 << 20,
		},
		Limits: Limits{UploadTTLSec: 900},
		GameIdentification: GameIdentification{
			Enabled: true,
			Model:   "elster-works/funkbild-game-classifier-v1",
		},
	}
}

func clonePtr[T any](p *T) *T {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}
