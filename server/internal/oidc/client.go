package oidc

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// Client talks to one configured provider. It is cheap to build; the
// discovered metadata and key set live in a provider state that a Cache
// shares between Clients built from equivalent settings. Safe for
// concurrent use.
type Client struct {
	s      Settings
	follow *http.Client // follows redirects: the plain userinfo request only
	manual *http.Client // every other provider request
	p      *providerState

	timeout         time.Duration
	userInfoTimeout time.Duration
	now             func() time.Time
}

// newClient builds a Client over the discovery state p. hc nil means a plain
// http.Client; its CheckRedirect is overridden for the requests that must not
// follow redirects.
func newClient(s Settings, hc *http.Client, p *providerState) *Client {
	if hc == nil {
		hc = &http.Client{}
	}
	return &Client{
		s:               s,
		follow:          hc,
		manual:          noRedirects(hc),
		p:               p,
		timeout:         requestTimeout,
		userInfoTimeout: plainUserInfoTimeout,
		now:             time.Now,
	}
}

// Settings returns the settings the Client was built from.
func (c *Client) Settings() Settings { return c.s }

// Cache keeps the discovered provider metadata and key set across sign-ins.
// The cache is keyed by the settings that shape discovery and client
// authentication (endpoints, client id and secret, auth method), so a
// changed provider is rediscovered on its next use. A failed discovery is
// not cached. Call Reset after a config change to drop it eagerly.
type Cache struct {
	mu  sync.Mutex
	key string
	p   *providerState
}

// Client returns a Client for s that reuses the cached discovery state when
// s describes the same provider as the last call.
func (c *Cache) Client(s Settings, hc *http.Client) *Client {
	key := s.providerKey()
	c.mu.Lock()
	if c.p == nil || c.key != key {
		c.key, c.p = key, &providerState{}
	}
	p := c.p
	c.mu.Unlock()
	return newClient(s, hc, p)
}

// Reset drops the cached provider state.
func (c *Cache) Reset() {
	c.mu.Lock()
	c.key, c.p = "", nil
	c.mu.Unlock()
}

// providerState is the discovered metadata, discovered once and shared by
// concurrent callers, and the provider's key set.
type providerState struct {
	mu     sync.Mutex
	meta   *metadata
	flight *discoveryFlight
	jwks   jwksState
}

type discoveryFlight struct {
	done chan struct{}
	meta *metadata
	err  error
}

// metadata is the authorization server metadata, from discovery or built
// from the explicit endpoints.
type metadata struct {
	raw    map[string]any
	issuer string
	// insecure allows plain-http endpoints: the issuer (or, without one, any
	// configured endpoint) is http.
	insecure bool
	// entraTemplate: the issuer is Microsoft Entra ID's multi-tenant
	// template, and an ID token's expected issuer substitutes its tid.
	entraTemplate bool
}

// endpoint resolves a metadata endpoint, as oauth4webapi's resolveEndpoint.
func (m *metadata) endpoint(stage Stage, name string) (*url.URL, error) {
	value, present := m.raw[name]
	s, ok := value.(string)
	u, err := url.Parse(s)
	if !ok || err != nil || u.Scheme == "" {
		msg := `authorization server metadata does not contain a valid "as.` + name + `"`
		if !present {
			return nil, failf(stage, msg, "metadata has no %s", name)
		}
		return nil, failf(stage, msg, "metadata %s is invalid", name)
	}
	if err := checkProtocol(stage, u, !m.insecure); err != nil {
		return nil, err
	}
	return u, nil
}

func (m *metadata) has(name string) bool {
	_, ok := m.raw[name]
	return ok
}

// metadata returns the provider metadata, discovering it on first use.
// Concurrent callers share one discovery, which is detached from the first
// caller's cancellation so one client hanging up does not fail the others.
func (c *Client) metadata(ctx context.Context) (*metadata, error) {
	p := c.p
	p.mu.Lock()
	if p.meta != nil {
		meta := p.meta
		p.mu.Unlock()
		return meta, nil
	}
	flight := p.flight
	if flight == nil {
		flight = &discoveryFlight{done: make(chan struct{})}
		p.flight = flight
		p.mu.Unlock()
		flight.meta, flight.err = c.loadMetadata(context.WithoutCancel(ctx))
		p.mu.Lock()
		p.flight = nil
		if flight.err == nil {
			p.meta = flight.meta
		}
		p.mu.Unlock()
		close(flight.done)
		return flight.meta, flight.err
	}
	p.mu.Unlock()
	select {
	case <-flight.done:
		return flight.meta, flight.err
	case <-ctx.Done():
		return nil, fail(StageDiscovery, msgAborted, ctx.Err())
	}
}

func (c *Client) loadMetadata(ctx context.Context) (*metadata, error) {
	s := &c.s
	// Configuration faults show the generic message.
	if s.ClientSecret == "" {
		return nil, failf(StageConfig, GenericMessage, "client secret is empty")
	}
	if s.ClientID == "" {
		return nil, failf(StageConfig, GenericMessage, "client id is empty")
	}
	if s.IssuerURL != "" {
		return c.discover(ctx)
	}
	if s.AuthorizationURL == "" || s.TokenURL == "" {
		return nil, failf(StageConfig, msgEndpointsIncomplete, "authorization and token URLs are required without an issuer")
	}
	authURL, err := parseURL(s.AuthorizationURL)
	if err != nil || !isHTTPScheme(authURL.Scheme) {
		return nil, failf(StageConfig, GenericMessage, "authorization URL %q is invalid", s.AuthorizationURL)
	}
	raw := map[string]any{
		"issuer":                 origin(authURL),
		"authorization_endpoint": s.AuthorizationURL,
		"token_endpoint":         s.TokenURL,
	}
	if s.UserInfoURL != "" {
		raw["userinfo_endpoint"] = s.UserInfoURL
	}
	insecure := false
	for _, value := range []string{s.AuthorizationURL, s.TokenURL, s.UserInfoURL} {
		if strings.HasPrefix(strings.ToLower(strings.TrimSpace(value)), "http:") {
			insecure = true
		}
	}
	return &metadata{raw: raw, issuer: origin(authURL), insecure: insecure}, nil
}

// discover fetches the provider's discovery document. An issuer URL that
// already points into /.well-known/ is fetched as is and its issuer is not
// compared; otherwise /.well-known/openid-configuration is appended and the
// document's issuer must equal the configured one (after URL
// normalisation), except for Entra ID's tenant template and Azure AD B2C,
// whose documents never match.
func (c *Client) discover(ctx context.Context) (*metadata, error) {
	server, err := parseURL(c.s.IssuerURL)
	if err != nil {
		return nil, failf(StageConfig, GenericMessage, "issuer URL %q is invalid: %v", c.s.IssuerURL, err)
	}
	insecure := server.Scheme == "http"
	if err := checkProtocol(StageDiscovery, server, !insecure); err != nil {
		return nil, err
	}
	serverHref := server.String()
	resolve := !strings.Contains(serverHref, "/.well-known/")
	target := *server
	if resolve {
		path := strings.Replace(server.EscapedPath()+"/.well-known/openid-configuration", "//", "/", 1)
		unescaped, err := url.PathUnescape(path)
		if err != nil {
			return nil, fail(StageConfig, GenericMessage, err)
		}
		target.Path, target.RawPath = unescaped, path
	}
	req, err := http.NewRequest(http.MethodGet, target.String(), nil)
	if err != nil {
		return nil, fail(StageDiscovery, GenericMessage, err)
	}
	req.Header.Set("Accept", "application/json")
	res, err := do(ctx, StageDiscovery, c.manual, req, c.timeout)
	if err != nil {
		return nil, err
	}
	if res.status != http.StatusOK {
		return nil, failf(StageDiscovery, msgStatus, "discovery answered HTTP %d", res.status)
	}
	raw, err := jsonObject(StageDiscovery, res, "application/json")
	if err != nil {
		return nil, err
	}
	issuer, ok := raw["issuer"].(string)
	if !ok || issuer == "" {
		return nil, failf(StageDiscovery, msgInvalid, "discovery document has no issuer")
	}
	meta := &metadata{raw: raw, issuer: issuer, insecure: insecure}
	if resolve {
		issuerURL, err := parseURL(issuer)
		if err != nil {
			return nil, failf(StageDiscovery, GenericMessage, "discovered issuer %q is invalid", issuer)
		}
		if issuerURL.String() != serverHref {
			switch {
			case origin(server) == "https://login.microsoftonline.com":
				meta.entraTemplate = true
			case strings.HasSuffix(server.Hostname(), ".b2clogin.com"):
			default:
				return nil, failf(StageDiscovery, msgIssuerMismatch, "expected issuer %q, discovered %q", serverHref, issuer)
			}
		}
	}
	return meta, nil
}

// AuthRequest binds the redirect and ID token to this sign-in. CodeVerifier is set when PKCE is enabled.
type AuthRequest struct {
	State        string
	CodeVerifier string
	Nonce        string
}

// AuthorizationURL builds the provider's authorization URL: the configured
// extra auth params, then redirect_uri, scope and state (which override
// auth params of the same name), the S256 code challenge when a verifier is
// given, and client_id and response_type=code unless the auth params set
// them. It discovers the provider on first use.
func (c *Client) AuthorizationURL(ctx context.Context, r AuthRequest) (string, error) {
	meta, err := c.metadata(ctx)
	if err != nil {
		return "", err
	}
	endpoint, err := meta.endpoint(StageDiscovery, "authorization_endpoint")
	if err != nil {
		return "", err
	}
	params := url.Values{}
	for key, value := range c.s.AuthParams {
		params.Set(key, value)
	}
	params.Set("redirect_uri", c.s.RedirectURI)
	params.Set("scope", c.s.scope())
	params.Set("state", r.State)
	if r.CodeVerifier != "" {
		params.Set("code_challenge", CodeChallenge(r.CodeVerifier))
		params.Set("code_challenge_method", "S256")
	}
	params.Set("nonce", r.Nonce)
	if !params.Has("client_id") {
		params.Set("client_id", c.s.ClientID)
	}
	if !params.Has("request_uri") && !params.Has("request") && !params.Has("response_type") {
		params.Set("response_type", "code")
	}
	query := endpoint.Query()
	for key, values := range params {
		for _, value := range values {
			query.Add(key, value)
		}
	}
	endpoint.RawQuery = query.Encode()
	return endpoint.String(), nil
}
