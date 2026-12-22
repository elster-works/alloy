package webhooks

import (
	"net/url"
	"regexp"
	"strings"
)

// Providers. Discord and Fluxer receive a chat message containing the clip
// link so the chat app unfurls its preview; generic endpoints receive the
// signed JSON envelope.
const (
	ProviderDiscord = "discord"
	ProviderFluxer  = "fluxer"
	ProviderGeneric = "generic"
)

// IsProvider reports whether p is a known provider.
func IsProvider(p string) bool {
	return p == ProviderDiscord || p == ProviderFluxer || p == ProviderGeneric
}

// isMessageProvider reports whether p posts chat messages rather than the
// JSON envelope.
func isMessageProvider(p string) bool {
	return p == ProviderDiscord || p == ProviderFluxer
}

// Limits of the admin inputs.
const (
	NameMaxLength   = 80
	URLMaxLength    = 2048
	SecretMaxLength = 200
)

// Headers sent to generic endpoints.
const (
	EventHeader     = "X-Funkbild-Event"
	DeliveryHeader  = "X-Funkbild-Delivery"
	SignatureHeader = "X-Funkbild-Signature"
)

// The canonical webhook hosts Discord hands out, including PTB and Canary.
var discordHosts = map[string]bool{
	"discord.com":        true,
	"ptb.discord.com":    true,
	"canary.discord.com": true,
}

var (
	discordPath = regexp.MustCompile(`^/api(/v\d+)?/webhooks/\d+/[\w-]+$`)
	// Fluxer Cloud and self-hosted instances use the same webhook path under
	// whichever API prefix the deployment exposes.
	fluxerPath = regexp.MustCompile(`^/(?:api/)?(?:v1/)?webhooks/\d+/[\w-]+$`)
)

// parseAbsolute parses an absolute URL the way the WHATWG parser would
// accept it for our purposes: a scheme and a host.
func parseAbsolute(raw string) *url.URL {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || u.Host == "" || u.Opaque != "" {
		return nil
	}
	return u
}

// IsDiscordURL reports whether raw is a Discord webhook URL.
func IsDiscordURL(raw string) bool {
	u := parseAbsolute(raw)
	return u != nil && strings.EqualFold(u.Scheme, "https") &&
		discordHosts[strings.ToLower(u.Hostname())] && discordPath.MatchString(u.EscapedPath())
}

// IsFluxerURL reports whether raw is a Fluxer webhook URL on any host.
func IsFluxerURL(raw string) bool {
	u := parseAbsolute(raw)
	return u != nil && strings.EqualFold(u.Scheme, "https") && fluxerPath.MatchString(u.EscapedPath())
}

// URLProblem checks an endpoint URL against its provider's rules and returns
// the message to show the admin, or "" when it is acceptable.
//
// This is endpoint sanity, not reachability. Unlike user-supplied avatar
// URLs (see media.FetchRemoteImage) there is no private-address guard: only
// admins configure webhooks, and a self-hosted instance announcing to a bot
// on the same box or LAN is the normal case, not an attack. The sender
// refuses to follow redirects, so a signed body cannot be bounced to an
// unintended host.
func URLProblem(provider, raw string) string {
	switch provider {
	case ProviderDiscord:
		if IsDiscordURL(raw) {
			return ""
		}
		return "Enter a Discord webhook URL, e.g. https://discord.com/api/webhooks/<id>/<token>"
	case ProviderFluxer:
		if IsFluxerURL(raw) {
			return ""
		}
		return "Enter a Fluxer webhook URL, e.g. https://api.fluxer.app/webhooks/<id>/<token>"
	}
	if !isHTTPURL(raw) {
		return "Enter an http:// or https:// endpoint URL"
	}
	return ""
}

func isHTTPURL(raw string) bool {
	u := parseAbsolute(raw)
	if u == nil {
		return false
	}
	scheme := strings.ToLower(u.Scheme)
	return scheme == "http" || scheme == "https"
}

// MaskURL hides the token segment of a message webhook URL so it stays
// recognisable in the admin list without handing the token back. Generic
// URLs are returned unchanged: the signing secret, not the URL, is their
// credential.
func MaskURL(provider, raw string) string {
	if !isMessageProvider(provider) {
		return raw
	}
	u := parseAbsolute(raw)
	if u == nil {
		return raw
	}
	escaped := u.EscapedPath()
	slash, rawSlash := strings.LastIndexByte(u.Path, '/'), strings.LastIndexByte(escaped, '/')
	if slash < 0 || rawSlash < 0 {
		return raw
	}
	// ASCII on purpose: a URL serializer would percent-encode "••••". The raw
	// path keeps the asterisks literal, which RFC 3986 allows in a path.
	masked := *u
	masked.Path = u.Path[:slash+1] + "****"
	masked.RawPath = escaped[:rawSlash+1] + "****"
	return masked.String()
}
