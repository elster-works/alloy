package oidc

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"
)

const (
	// requestTimeout bounds each provider request, headers and body
	// (openid-client's default of 30 seconds).
	requestTimeout = 30 * time.Second
	// plainUserInfoTimeout bounds the userinfo request of providers without
	// the openid scope: a provider that stalls mid-response must not pin the
	// sign-in request forever.
	plainUserInfoTimeout = 10 * time.Second
	// maxResponseBytes bounds every provider response body. Discovery
	// documents, key sets, token and userinfo responses are a few KiB.
	maxResponseBytes = 1 << 20
	userAgent        = "Funkbild"
)

type response struct {
	status int
	header http.Header
	body   []byte
}

// contentType is the media type before any parameters, compared verbatim as
// oauth4webapi did.
func (r *response) contentType() string {
	ct, _, _ := strings.Cut(r.header.Get("Content-Type"), ";")
	return ct
}

// do sends req with its own deadline covering headers and body, and reads
// at most maxResponseBytes.
func do(ctx context.Context, stage Stage, hc *http.Client, req *http.Request, timeout time.Duration) (*response, error) {
	reqCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req = req.WithContext(reqCtx)
	if req.Header.Get("User-Agent") == "" {
		req.Header.Set("User-Agent", userAgent)
	}
	res, err := hc.Do(req)
	if err != nil {
		return nil, requestFailure(stage, ctx, err)
	}
	defer res.Body.Close()
	body, err := io.ReadAll(io.LimitReader(res.Body, maxResponseBytes+1))
	if err != nil {
		return nil, requestFailure(stage, ctx, err)
	}
	if len(body) > maxResponseBytes {
		return nil, failf(stage, msgTooLarge, "%s answered with more than %d bytes", req.URL.Redacted(), maxResponseBytes)
	}
	return &response{status: res.StatusCode, header: res.Header, body: body}, nil
}

// jsonObject parses a JSON object body. Like oauth4webapi, the content type
// is only looked at when the body does not parse, to pick the message.
func jsonObject(stage Stage, r *response, contentTypes ...string) (map[string]any, error) {
	var value any
	if err := decodeJSON(r.body, &value); err != nil {
		ct := r.contentType()
		for _, want := range contentTypes {
			if ct == want {
				return nil, fail(stage, msgParse, err)
			}
		}
		return nil, failf(stage, msgContentType, "content-type %q", ct)
	}
	obj, ok := value.(map[string]any)
	if !ok {
		return nil, failf(stage, msgInvalid, "response body is not a JSON object")
	}
	return obj, nil
}

func decodeJSON(data []byte, v any) error {
	data = bytes.TrimPrefix(data, []byte("\ufeff"))
	dec := json.NewDecoder(bytes.NewReader(data))
	if err := dec.Decode(v); err != nil {
		return err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return errors.New("trailing data after JSON value")
	}
	return nil
}

// hasChallenge reports a WWW-Authenticate challenge, which openid-client
// raised as its own error type; the browser saw the generic message.
func hasChallenge(r *response) bool {
	return strings.TrimSpace(r.header.Get("WWW-Authenticate")) != ""
}

// noRedirects is hc with redirects returned instead of followed.
func noRedirects(hc *http.Client) *http.Client {
	clone := *hc
	clone.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &clone
}
