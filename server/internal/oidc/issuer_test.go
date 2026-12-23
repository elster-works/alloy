package oidc

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func TestMatchIssuer(t *testing.T) {
	const tenant = "11111111-2222-3333-4444-555555555555"
	const otherTenant = "99999999-2222-3333-4444-555555555555"
	const entra = "https://login.microsoftonline.com/"
	cases := []struct {
		name, issuerURL, authorizationURL, issuer string
		want                                      IssuerMatch
	}{
		{"same issuer", "https://idp.example.com/realm", "", "https://idp.example.com/realm", IssuerMatches},
		{"host case and default port", "https://IDP.example.com:443", "", "https://idp.example.com/", IssuerUnknown},
		{"no path", "https://idp.example.com", "", "https://idp.example.com", IssuerMatches},
		{"no path, slash", "https://idp.example.com", "", "https://idp.example.com/", IssuerUnknown},
		{"another path", "https://idp.example.com/realm", "", "https://idp.example.com/other", IssuerDiffers},
		{"a path's trailing slash", "https://idp.example.com/realm/", "", "https://idp.example.com/realm", IssuerDiffers},
		{"another host", "https://idp.example.com", "", "https://old.example.com", IssuerDiffers},
		{"another scheme", "https://idp.example.com", "", "http://idp.example.com", IssuerDiffers},
		{"not a URL", "https://idp.example.com", "", "idp", IssuerDiffers},
		{"unparsable settings", "http://", "", "https://idp.example.com", IssuerDiffers},

		// Discovery takes the issuer from a document URL as it is.
		{"discovery document", "https://idp.example.com/realm/.well-known/openid-configuration", "", "https://idp.example.com/realm", IssuerMatches},
		{"discovery document, slash", "https://idp.example.com/realm/.well-known/openid-configuration", "", "https://idp.example.com/realm/", IssuerUnknown},
		{"discovery document of another host", "https://idp.internal/.well-known/openid-configuration", "", "https://idp.example.com", IssuerUnknown},

		// Without an issuer URL it is the authorization endpoint's origin.
		{"manual endpoints", "", "https://idp.example.com/oauth/authorize", "https://idp.example.com", IssuerMatches},
		{"manual endpoints, slash", "", "https://idp.example.com/oauth/authorize", "https://idp.example.com/", IssuerDiffers},
		{"manual endpoints of another host", "", "https://idp.example.com/authorize", "https://old.example.com", IssuerDiffers},
		{"nothing configured", "", "", "", IssuerDiffers},

		{"Entra tenant", entra + tenant + "/v2.0", "", entra + tenant + "/v2.0", IssuerMatches},
		{"another Entra tenant", entra + tenant + "/v2.0", "", entra + otherTenant + "/v2.0", IssuerDiffers},
		{"Entra template", entra + "common/v2.0", "", entra + tenant + "/v2.0", IssuerMatches},
		{"Entra template for organizations", entra + "organizations/v2.0", "", entra + tenant + "/v2.0", IssuerMatches},
		{"Entra template document", entra + "common/v2.0/.well-known/openid-configuration", "", entra + tenant + "/v2.0", IssuerMatches},
		{"Entra template of the v1 endpoint", entra + "common", "", "https://sts.windows.net/" + tenant + "/", IssuerUnknown},
		{"Entra template, another version", entra + "common/v2.0", "", entra + tenant, IssuerUnknown},
		{"Entra tenant by domain", entra + "contoso.com/v2.0", "", entra + tenant + "/v2.0", IssuerUnknown},
		{"Entra template, another provider", entra + "common/v2.0", "", "https://idp.example.com", IssuerDiffers},

		{"B2C policy", "https://contoso.b2clogin.com/contoso/policy/v2.0", "", "https://contoso.b2clogin.com/" + tenant + "/v2.0/", IssuerUnknown},
	}
	for _, tc := range cases {
		if got := MatchIssuer(tc.issuerURL, tc.authorizationURL, tc.issuer); got != tc.want {
			t.Errorf("%s: MatchIssuer(%q, %q, %q) = %d, want %d", tc.name, tc.issuerURL, tc.authorizationURL, tc.issuer, got, tc.want)
		}
	}
}

// The profile names the issuer and subject of the verified ID token, exactly.
func TestExchangeIdentity(t *testing.T) {
	idp := newIdP(t)
	c := New(idp.settings(), nil)
	cb, _ := startFlow(t, c, "nonce-1")
	idp.configure(func(cfg *idpConfig) {
		cfg.verifier = cb.CodeVerifier
		cfg.idClaims = map[string]any{"sub": " User-1 "}
		// Nothing signs or checks the issuer of a plain userinfo response.
		cfg.userInfo = map[string]any{"sub": " User-1 ", "iss": "https://evil.example.com"}
	})
	p, err := c.Exchange(context.Background(), cb)
	if err != nil {
		t.Fatalf("Exchange: %v", err)
	}
	if p.Issuer != idp.issuer() || p.ProviderAccountID != " User-1 " {
		t.Fatalf("identity %q at %q", p.ProviderAccountID, p.Issuer)
	}

	// Userinfo has to name the very same subject.
	idp.configure(func(cfg *idpConfig) { cfg.userInfo = map[string]any{"sub": "User-1"} })
	_, err = c.Exchange(context.Background(), cb)
	expectError(t, err, StageUserInfo, msgAttribute)
}

type roundTripper func(*http.Request) (*http.Response, error)

func (f roundTripper) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// Entra ID's shared endpoints publish one issuer template for all tenants. The
// identity belongs to the tenant that signed the token.
func TestExchangeEntraTemplate(t *testing.T) {
	const tenant = "11111111-2222-3333-4444-555555555555"
	idp := newIdP(t)
	server, err := url.Parse(idp.issuer())
	if err != nil {
		t.Fatal(err)
	}
	hc := &http.Client{Transport: roundTripper(func(r *http.Request) (*http.Response, error) {
		r = r.Clone(r.Context())
		r.URL.Scheme, r.URL.Host = server.Scheme, server.Host
		if i := strings.Index(r.URL.Path, wellKnownSegment); i > 0 {
			r.URL.Path = r.URL.Path[i:]
		}
		return http.DefaultTransport.RoundTrip(r)
	})}
	idp.configure(func(cfg *idpConfig) {
		cfg.discovery = map[string]any{
			"issuer":                 entraOrigin + "/{tenantid}/v2.0",
			"authorization_endpoint": entraOrigin + "/authorize",
			"token_endpoint":         entraOrigin + "/token",
			"userinfo_endpoint":      entraOrigin + "/userinfo",
			"jwks_uri":               entraOrigin + "/jwks",
		}
	})
	for _, issuerURL := range []string{
		entraOrigin + "/common/v2.0",
		entraOrigin + "/common/v2.0/.well-known/openid-configuration",
	} {
		s := idp.settings()
		s.IssuerURL = issuerURL
		c := New(s, hc)
		cb, _ := startFlow(t, c, "nonce-1")
		idp.configure(func(cfg *idpConfig) {
			cfg.verifier = cb.CodeVerifier
			cfg.idClaims = map[string]any{"iss": entraOrigin + "/" + tenant + "/v2.0", "tid": tenant}
		})
		p, err := c.Exchange(context.Background(), cb)
		if err != nil {
			t.Fatalf("%s: %v", issuerURL, err)
		}
		if p.Issuer != entraOrigin+"/"+tenant+"/v2.0" {
			t.Fatalf("%s: issuer %q", issuerURL, p.Issuer)
		}
		if MatchIssuer(issuerURL, "", p.Issuer) != IssuerMatches {
			t.Fatalf("%s does not match the issuer it signed in with", issuerURL)
		}

		// A token of one tenant cannot claim to come from another.
		idp.configure(func(cfg *idpConfig) { cfg.idClaims["tid"] = "99999999-2222-3333-4444-555555555555" })
		_, err = c.Exchange(context.Background(), cb)
		expectError(t, err, StageIDToken, msgClaim)
	}
}
