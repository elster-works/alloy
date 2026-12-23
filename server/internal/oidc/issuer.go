package oidc

import (
	"net/url"
	"strings"

	"github.com/elster-works/funkbild/server/internal/httpx"
)

const (
	entraOrigin = "https://login.microsoftonline.com"
	// The v1 endpoints of Entra ID issue tokens under another host.
	entraV1Origin = "https://sts.windows.net"
	b2cHostSuffix = ".b2clogin.com"
)

// IssuerMatch says whether ID tokens of the configured provider carry an
// issuer. The values are ordered by certainty.
type IssuerMatch int

const (
	// IssuerDiffers: the provider never signs in with that issuer.
	IssuerDiffers IssuerMatch = iota
	// IssuerUnknown: only the provider's discovery document can tell.
	IssuerUnknown
	// IssuerMatches: the provider signs in with that issuer.
	IssuerMatches
)

// MatchIssuer compares the issuer of an earlier sign-in with the configured
// provider, going by the settings alone, so it can run where a request to the
// provider cannot. It follows the rules discovery applies to the issuer.
func MatchIssuer(issuerURL, authorizationURL, issuer string) IssuerMatch {
	if issuerURL == "" {
		u, err := parseURL(authorizationURL)
		if err == nil && origin(u) == issuer {
			return IssuerMatches
		}
		return IssuerDiffers
	}
	actual, err := parseURL(issuer)
	if err != nil {
		return IssuerDiffers
	}
	// A provider serves the document below its issuer, but discovery takes
	// the issuer from a directly configured document without comparing them.
	prefix, _, document := strings.Cut(strings.TrimSpace(issuerURL), wellKnownSegment)
	configured, err := parseURL(prefix)
	if err != nil {
		return IssuerDiffers
	}
	switch {
	case prefix == issuer:
		return IssuerMatches
	case configured.String() == actual.String():
		// Spelled differently, for example with a trailing slash. Sign-in
		// compares issuers exactly, and only the provider knows its spelling.
		return IssuerUnknown
	case origin(configured) == entraOrigin:
		return matchEntraIssuer(configured, actual)
	case document, strings.HasSuffix(configured.Hostname(), b2cHostSuffix):
		return IssuerUnknown
	}
	return IssuerDiffers
}

// matchEntraIssuer handles URLs that name a tenant other than by the id its
// tokens carry: any tenant ("common", "organizations") or one by domain name.
func matchEntraIssuer(configured, actual *url.URL) IssuerMatch {
	if o := origin(actual); o != entraOrigin && o != entraV1Origin {
		return IssuerDiffers
	}
	tenant, version := cutTenant(configured)
	actualTenant, actualVersion := cutTenant(actual)
	switch {
	case tenant == "common" || tenant == "organizations":
		if origin(actual) == entraOrigin && version == actualVersion && httpx.IsUUID(actualTenant) {
			return IssuerMatches
		}
	case httpx.IsUUID(tenant) && !strings.EqualFold(tenant, actualTenant):
		return IssuerDiffers
	}
	return IssuerUnknown
}

func cutTenant(u *url.URL) (tenant, version string) {
	tenant, version, _ = strings.Cut(strings.Trim(u.Path, "/"), "/")
	return tenant, version
}
