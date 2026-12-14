package webauthn

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"strings"
)

// decodeBase64URL decodes base64url with or without padding.
//
// Browsers send canonical unpadded base64url, so characters outside the
// alphabet and stray lengths are refused.
func decodeBase64URL(s string) ([]byte, bool) {
	trimmed := strings.TrimRight(s, "=")
	if len(s)-len(trimmed) > 2 {
		return nil, false
	}
	out, err := base64.RawURLEncoding.DecodeString(trimmed)
	return out, err == nil
}

func isBase64URL(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '=', c == '-', c == '_',
			c >= 'A' && c <= 'Z', c >= 'a' && c <= 'z', c >= '0' && c <= '9':
		default:
			return false
		}
	}
	return true
}

func encodeBase64URL(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

const (
	createType = "webauthn.create"
	getType    = "webauthn.get"
)

// Keep the exact client bytes for the signature, including any leading BOM.
// Token binding is checked separately because the ceremonies differ.
type clientData struct {
	raw          []byte
	tokenBinding json.RawMessage
}

func (r *credentialResponse) checkClient(expected, challenge string, ctx Context) (*clientData, error) {
	if r.ID == "" {
		return nil, verificationErrorf("Missing credential ID")
	}
	if r.ID != r.RawID {
		return nil, verificationErrorf("Credential ID was not base64url-encoded")
	}
	if r.Type != publicKeyCredentialType {
		return nil, verificationErrorf(`Unexpected credential type, expected "public-key"`)
	}

	raw, ok := decodeBase64URL(r.ClientDataJSON)
	if !ok {
		return nil, verificationErrorf("clientDataJSON was not base64url")
	}
	// A map keeps the member names case-sensitive and their original JSON types.
	var members map[string]json.RawMessage
	text := bytes.TrimPrefix(raw, []byte{0xef, 0xbb, 0xbf})
	if err := json.Unmarshal(text, &members); err != nil || members == nil {
		return nil, verificationErrorf("clientDataJSON was not a JSON object")
	}

	kind := "registration"
	if expected == getType {
		kind = "authentication"
	}
	if !jsonEquals(members["type"], expected) {
		return nil, verificationErrorf("Unexpected %s response type", kind)
	}
	if !jsonEquals(members["challenge"], challenge) {
		return nil, verificationErrorf("Unexpected %s response challenge", kind)
	}
	// Only assertions check the top origin. Safari may omit it.
	if expected == getType && jsonTruthy(members["topOrigin"]) {
		if jsonTruthy(members["crossOrigin"]) {
			return nil, verificationErrorf("Detected cross-origin authentication response")
		}
		return nil, verificationErrorf("Unexpected top origin within a non-cross-origin authentication response")
	}
	if !jsonEquals(members["origin"], ctx.Origin) {
		return nil, verificationErrorf("Unexpected %s response origin, expected %q", kind, ctx.Origin)
	}
	return &clientData{raw: raw, tokenBinding: members["tokenBinding"]}, nil
}

// jsonString returns the string a member holds, if it is one.
func jsonString(raw json.RawMessage) (string, bool) {
	if len(raw) == 0 || raw[0] != '"' {
		return "", false
	}
	var s string
	if json.Unmarshal(raw, &s) != nil {
		return "", false
	}
	return s, true
}

// jsonEquals is `value === want` for a string want.
func jsonEquals(raw json.RawMessage, want string) bool {
	s, ok := jsonString(raw)
	return ok && s == want
}

// jsonTruthy is JavaScript truthiness of a parsed JSON member; an absent
// member is undefined.
func jsonTruthy(raw json.RawMessage) bool {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 {
		return false
	}
	switch raw[0] {
	case 'n', 'f':
		return false
	case 't', '{', '[':
		return true
	case '"':
		return len(raw) > 2
	}
	var f float64
	if json.Unmarshal(raw, &f) != nil {
		// Out of float64 range: JSON.parse gives ±Infinity, which is truthy.
		return true
	}
	return f != 0
}

// checkTokenBinding validates the optional token binding. The two ceremonies accept
// different spellings of the third status ("not-supported" at registration,
// "notSupported" at authentication).
func (client *clientData) checkTokenBinding(unsupported string) error {
	raw := client.tokenBinding
	if !jsonTruthy(raw) {
		return nil
	}
	raw = bytes.TrimSpace(raw)
	if raw[0] != '{' && raw[0] != '[' {
		return verificationErrorf("Unexpected value for TokenBinding")
	}
	var members map[string]json.RawMessage
	if raw[0] == '{' {
		_ = json.Unmarshal(raw, &members)
	}
	status, ok := jsonString(members["status"])
	if !ok || (status != "present" && status != "supported" && status != unsupported) {
		return verificationErrorf("Unexpected tokenBinding.status value")
	}
	return nil
}
