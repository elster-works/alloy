package oidc

import (
	"context"
	"net/http"
	"regexp"
)

// bearerToken is visible ASCII only (an RFC 7230 header value without
// whitespace). Go would send anything else, but a token that is not a valid
// header value is a broken provider.
var bearerToken = regexp.MustCompile(`^[\x21-\x7E]+$`)

// userInfo calls the discovered or configured userinfo endpoint. It accepts a
// JSON or signed JWT response, whose sub must be the ID token's.
func (c *Client) userInfo(ctx context.Context, meta *metadata, accessToken, expectedSubject string) (map[string]any, error) {
	const stage = StageUserInfo
	if !bearerToken.MatchString(accessToken) {
		return nil, failf(stage, msgMalformedToken, "access token has characters outside visible ASCII")
	}
	endpoint, err := meta.endpoint(stage, "userinfo_endpoint")
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequest(http.MethodGet, endpoint.String(), nil)
	if err != nil {
		return nil, fail(stage, GenericMessage, err)
	}
	req.Header.Set("Accept", "application/json, application/jwt")
	req.Header.Set("Authorization", "Bearer "+accessToken)
	res, err := do(ctx, stage, c.manual, req, c.timeout)
	if err != nil {
		return nil, err
	}
	if hasChallenge(res) {
		return nil, failf(stage, GenericMessage, "userinfo answered HTTP %d with a WWW-Authenticate challenge", res.status)
	}
	if res.status != http.StatusOK {
		return nil, failf(stage, msgStatus, "userinfo answered HTTP %d", res.status)
	}
	var claims map[string]any
	if res.contentType() == "application/jwt" {
		t, err := parseJWT(stage, string(res.body), algChecker(stage, meta, "userinfo_signing_alg_values_supported", ""), c.now().Unix())
		if err != nil {
			return nil, err
		}
		if _, ok := t.claims["aud"]; ok {
			if err := c.checkAudience(stage, t.claims); err != nil {
				return nil, err
			}
		}
		if _, ok := t.claims["iss"]; ok {
			if err := c.checkIssuer(stage, meta, t.claims); err != nil {
				return nil, err
			}
		}
		if err := c.verifySignature(ctx, stage, meta, t); err != nil {
			return nil, err
		}
		claims = t.claims
	} else {
		if claims, err = jsonObject(stage, res, "application/json"); err != nil {
			return nil, err
		}
	}
	sub, ok := claims["sub"].(string)
	if !ok || sub == "" {
		return nil, failf(stage, msgInvalid, "userinfo response has no sub")
	}
	if sub != expectedSubject {
		return nil, failf(stage, msgAttribute, "userinfo sub does not match the ID token")
	}
	return claims, nil
}
