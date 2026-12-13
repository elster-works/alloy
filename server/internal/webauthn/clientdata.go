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

// clientData holds the clientDataJSON members the verifier reads. Keep the original
// JSON types until each field is validated.
type clientData struct {
	typ          json.RawMessage
	challenge    json.RawMessage
	origin       json.RawMessage
	tokenBinding json.RawMessage
	crossOrigin  json.RawMessage
	topOrigin    json.RawMessage
}

func decodeClientData(encoded string) (clientData, []byte, error) {
	raw, ok := decodeBase64URL(encoded)
	if !ok {
		return clientData{}, nil, verificationErrorf("clientDataJSON was not base64url")
	}
	// TextDecoder dropped a leading byte order mark before JSON.parse.
	text := bytes.TrimPrefix(raw, []byte{0xef, 0xbb, 0xbf})
	var members map[string]json.RawMessage
	if err := json.Unmarshal(text, &members); err != nil || members == nil {
		return clientData{}, nil, verificationErrorf("clientDataJSON was not a JSON object")
	}
	// Keys match exactly; encoding/json would fold case for struct fields.
	return clientData{
		typ:          members["type"],
		challenge:    members["challenge"],
		origin:       members["origin"],
		tokenBinding: members["tokenBinding"],
		crossOrigin:  members["crossOrigin"],
		topOrigin:    members["topOrigin"],
	}, raw, nil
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
func checkTokenBinding(raw json.RawMessage, statuses ...string) error {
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
	status := members["status"]
	for _, want := range statuses {
		if jsonEquals(status, want) {
			return nil
		}
	}
	return verificationErrorf("Unexpected tokenBinding.status value")
}
