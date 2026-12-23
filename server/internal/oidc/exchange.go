package oidc

import (
	"context"
	"encoding/base64"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

// Callback is the redirect back from the provider.
type Callback struct {
	// Query is the callback request's query string.
	Query url.Values
	// State is the state the authorization request carried.
	State string
	// CodeVerifier is the PKCE verifier, or "" when PKCE was off.
	CodeVerifier string
	// Nonce binds the ID token to this authorization request.
	Nonce string
}

// Exchange validates the callback parameters, redeems the code at the token
// endpoint, validates the ID token, calls the userinfo endpoint when
// configured, and returns the profile the sign-in flow uses.
func (c *Client) Exchange(ctx context.Context, cb Callback) (*Profile, error) {
	meta, err := c.metadata(ctx)
	if err != nil {
		return nil, err
	}
	code, err := validateCallback(meta, cb.Query, cb.State)
	if err != nil {
		return nil, err
	}
	tokens, err := c.redeem(ctx, meta, code, cb.CodeVerifier)
	if err != nil {
		return nil, err
	}
	if tokens.idToken == "" {
		return nil, failf(StageToken, msgInvalid, "token response has no id_token")
	}
	claims, err := c.validateIDToken(ctx, meta, tokens.idToken, cb.Nonce)
	if err != nil {
		return nil, err
	}

	raw := claims
	if c.s.FetchUserInfo && tokens.accessToken != "" {
		userInfo, err := c.userInfo(ctx, meta, tokens.accessToken, claims["sub"].(string))
		if err != nil {
			return nil, err
		}
		raw = make(map[string]any, len(claims)+len(userInfo))
		for k, v := range claims {
			raw[k] = v
		}
		for k, v := range userInfo {
			raw[k] = v
		}
	}
	profile, err := ProfileFromClaims(raw, c.s)
	if err != nil {
		return nil, err
	}
	// Not from raw: the userinfo response may bring an iss of its own, which
	// nothing has checked.
	profile.Issuer = claims["iss"].(string)
	return profile, nil
}

// validateCallback checks the authorization response parameters the way
// oauth4webapi's validateAuthResponse does and returns the code.
func validateCallback(meta *metadata, q url.Values, expectedState string) (string, error) {
	duplicate := func(name string) error {
		return failf(StageCallback, msgInvalid, "%q parameter must be provided only once", name)
	}
	for _, name := range []string{"response", "iss", "state", "error"} {
		if len(q[name]) > 1 {
			return "", duplicate(name)
		}
	}
	iss, hasState := q.Get("iss"), len(q["state"]) > 0
	if q.Get("response") != "" {
		return "", failf(StageCallback, msgInvalid, "callback carries a JARM response")
	}
	if iss == "" && truthy(meta.raw["authorization_response_iss_parameter_supported"]) {
		return "", failf(StageCallback, msgInvalid, "callback has no iss parameter")
	}
	if iss != "" && iss != meta.issuer {
		return "", failf(StageCallback, msgInvalid, "callback iss %q does not match issuer %q", iss, meta.issuer)
	}
	switch {
	case expectedState == "" && hasState:
		return "", failf(StageCallback, msgInvalid, "unexpected state parameter")
	case expectedState != "" && !hasState:
		return "", failf(StageCallback, msgInvalid, "callback has no state parameter")
	case expectedState != "" && q.Get("state") != expectedState:
		return "", failf(StageCallback, msgInvalid, "callback state does not match")
	}
	if errCode := q.Get("error"); errCode != "" {
		msg := providerMessage("OAuth provider rejected the sign-in", errCode, q.Get("error_description"), 0)
		return "", fail(StageAuthorization, msg, nil)
	}
	if q.Has("id_token") || q.Has("token") {
		return "", failf(StageCallback, msgUnsupported, "implicit and hybrid flows are not supported")
	}
	// A provider error takes precedence over any returned code.
	if len(q["code"]) > 1 {
		return "", duplicate("code")
	}
	code := q.Get("code")
	if code == "" {
		return "", failf(StageCallback, msgInvalid, "no authorization code in the callback")
	}
	return code, nil
}

type tokenResponse struct {
	accessToken string
	idToken     string
}

// redeem sends the authorization code grant and validates the response's
// shape. The ID token is validated separately.
func (c *Client) redeem(ctx context.Context, meta *metadata, code, verifier string) (*tokenResponse, error) {
	endpoint, err := meta.endpoint(StageToken, "token_endpoint")
	if err != nil {
		return nil, err
	}
	// The token request's redirect_uri is the callback URL without query or
	// fragment, normalised as a WHATWG URL serialises it.
	redirectURI := c.s.RedirectURI
	if u, err := parseURL(redirectURI); err == nil {
		u.RawQuery, u.Fragment, u.RawFragment, u.ForceQuery = "", "", "", false
		redirectURI = u.String()
	}
	form := url.Values{}
	form.Set("redirect_uri", redirectURI)
	form.Set("code", code)
	if verifier != "" {
		form.Set("code_verifier", verifier)
	}
	form.Set("grant_type", "authorization_code")
	header := http.Header{}
	header.Set("Accept", "application/json")
	header.Set("Content-Type", "application/x-www-form-urlencoded;charset=UTF-8")
	if c.s.TokenAuthMethod == ClientSecretBasic {
		credentials := formURLEncode(c.s.ClientID) + ":" + formURLEncode(c.s.ClientSecret)
		header.Set("Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte(credentials)))
	} else {
		form.Set("client_id", c.s.ClientID)
		form.Set("client_secret", c.s.ClientSecret)
	}
	req, err := http.NewRequest(http.MethodPost, endpoint.String(), strings.NewReader(form.Encode()))
	if err != nil {
		return nil, fail(StageToken, GenericMessage, err)
	}
	req.Header = header
	res, err := do(ctx, StageToken, c.manual, req, c.timeout)
	if err != nil {
		return nil, err
	}
	if res.status != http.StatusOK {
		return nil, tokenErrorResponse(res)
	}
	body, err := jsonObject(StageToken, res, "application/json")
	if err != nil {
		return nil, err
	}
	accessToken, ok := body["access_token"].(string)
	if !ok || accessToken == "" {
		return nil, failf(StageToken, msgInvalid, "token response has no access_token")
	}
	tokenType, ok := body["token_type"].(string)
	if !ok || tokenType == "" {
		return nil, failf(StageToken, msgInvalid, "token response has no token_type")
	}
	if value, present := body["expires_in"]; present {
		if n, ok := expiresIn(value); !ok || n < 0 {
			return nil, failf(StageToken, msgInvalid, "token response expires_in is invalid")
		}
	}
	if value, present := body["refresh_token"]; present {
		if s, ok := value.(string); !ok || s == "" {
			return nil, failf(StageToken, msgInvalid, "token response refresh_token is invalid")
		}
	}
	if value, present := body["scope"]; present {
		if _, ok := value.(string); !ok {
			return nil, failf(StageToken, msgInvalid, "token response scope must be a string")
		}
	}
	idToken := ""
	if value, present := body["id_token"]; present {
		if idToken, ok = value.(string); !ok || idToken == "" {
			return nil, failf(StageToken, msgInvalid, "token response id_token is invalid")
		}
	}
	// oauth4webapi checked the ID token before the token type; the order only
	// decides which message a doubly broken response gets.
	switch strings.ToLower(tokenType) {
	case "bearer", "dpop":
	default:
		return nil, failf(StageToken, msgUnsupported, "unsupported token_type %q", tokenType)
	}
	return &tokenResponse{accessToken: accessToken, idToken: idToken}, nil
}

// tokenErrorResponse classifies a non-200 token response: a challenge, an
// OAuth error body (shown with the provider's error code), or a bare status.
func tokenErrorResponse(res *response) error {
	if hasChallenge(res) {
		return failf(StageToken, GenericMessage, "token endpoint answered HTTP %d with a WWW-Authenticate challenge", res.status)
	}
	if res.status > 399 && res.status < 500 {
		if res.contentType() != "application/json" {
			return failf(StageToken, msgContentType, "token endpoint answered HTTP %d with content-type %q", res.status, res.contentType())
		}
		var body map[string]any
		if decodeJSON(res.body, &body) == nil {
			if code, ok := body["error"].(string); ok && code != "" {
				description, _ := body["error_description"].(string)
				msg := providerMessage("OAuth provider rejected the request", code, description, res.status)
				return fail(StageToken, msg, nil)
			}
		}
	}
	return failf(StageToken, msgStatus, "token endpoint answered HTTP %d", res.status)
}

var basicEscapes = strings.NewReplacer("-", "%2D", "_", "%5F", ".", "%2E", "~", "%7E")

// formURLEncode is oauth4webapi's encoding of Basic credentials:
// application/x-www-form-urlencoded with -_.~ escaped too.
func formURLEncode(value string) string {
	return basicEscapes.Replace(url.QueryEscape(value))
}

var jsFloatPrefix = regexp.MustCompile(`^[+-]?(Infinity|(\d+\.?\d*|\.\d+)([eE][+-]?\d+)?)`)

// expiresIn reads expires_in as oauth4webapi did: a number, or a string
// through parseFloat; it must be finite.
func expiresIn(value any) (float64, bool) {
	switch v := value.(type) {
	case float64:
		return v, true
	case string:
		m := jsFloatPrefix.FindString(strings.TrimLeft(v, " \t\n\v\f\r\u00a0\u2028\u2029\ufeff"))
		if m == "" || strings.HasSuffix(m, "Infinity") {
			return 0, false
		}
		n, err := strconv.ParseFloat(m, 64)
		if err != nil || math.IsInf(n, 0) {
			return 0, false
		}
		return n, true
	}
	return 0, false
}

func truthy(value any) bool {
	switch v := value.(type) {
	case nil:
		return false
	case bool:
		return v
	case string:
		return v != ""
	case float64:
		return v != 0 && !math.IsNaN(v)
	}
	return true
}
