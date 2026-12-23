package webauthn

import (
	"encoding/json"
	"math"
	"slices"

	"github.com/elster-works/funkbild/server/internal/httpx"
)

// Transports are the authenticator transports a registration may report and
// a stored credential may list.
var Transports = []string{"ble", "cable", "hybrid", "internal", "nfc", "smart-card", "usb"}

var authenticatorAttachments = []string{"cross-platform", "platform"}

// credentialResponse holds the members common to registration and sign-in.
// Decode uses exact member names and collects field issues for Validate.
// Verification also rejects any response with issues.
type credentialResponse struct {
	ID             string
	RawID          string
	Type           string
	ClientDataJSON string

	issues []fieldIssue
}

// RegistrationResponse is the response member of WebAuthnRegistrationVerifyRequest.
type RegistrationResponse struct {
	credentialResponse
	AttestationObject string
	Transports        []string // nil when absent
}

// AuthenticationResponse is the response member of WebAuthnAuthenticationVerifyRequest.
type AuthenticationResponse struct {
	credentialResponse
	AuthenticatorData string
	Signature         string
	// UserHandle is the handle from the passkey's registration.
	// The signature does not cover it: match it with the stored one.
	UserHandle string
}

type fieldIssue struct{ path, message string }

// Validate records the response's problems under prefix (normally "response").
func (r *credentialResponse) Validate(v *httpx.Validator, prefix string) {
	for _, issue := range r.checked() {
		path := prefix
		if issue.path != "" {
			path += "." + issue.path
		}
		v.Add(path, issue.message)
	}
}

// A zero value (member absent from the request) is missing.
var missingResponse = []fieldIssue{{"", "Required"}}

func (r *credentialResponse) checked() []fieldIssue {
	if r.issues == nil && r.ID == "" && r.RawID == "" && r.Type == "" && r.ClientDataJSON == "" {
		return missingResponse
	}
	return r.issues
}

func (r *credentialResponse) decode(data []byte, read func(*fields)) {
	d := &fields{issues: []fieldIssue{}}
	if json.Unmarshal(data, &d.members) != nil || d.members == nil {
		d.add("", "Expected object")
	}
	r.ID = d.str("id", true)
	r.RawID = d.str("rawId", true)
	d.enum("authenticatorAttachment", false, authenticatorAttachments)
	d.record("clientExtensionResults")
	r.Type = d.enum("type", true, []string{publicKeyCredentialType})

	inner := &fields{prefix: "response.", members: d.record("response")}
	r.ClientDataJSON = inner.str("clientDataJSON", true)
	read(inner)
	r.issues = append(d.issues, inner.issues...)
}

func (r *RegistrationResponse) UnmarshalJSON(data []byte) error {
	*r = RegistrationResponse{}
	r.decode(data, func(inner *fields) {
		r.AttestationObject = inner.str("attestationObject", true)
		inner.str("authenticatorData", false)
		r.Transports = inner.enumArray("transports", Transports)
		inner.integer("publicKeyAlgorithm")
		inner.str("publicKey", false)
	})
	return nil
}

func (r *AuthenticationResponse) UnmarshalJSON(data []byte) error {
	*r = AuthenticationResponse{}
	r.decode(data, func(inner *fields) {
		r.AuthenticatorData = inner.str("authenticatorData", true)
		r.Signature = inner.str("signature", true)
		r.UserHandle = inner.userHandle()
	})
	return nil
}

// fields reads typed members out of one JSON object, collecting issues.
type fields struct {
	prefix  string
	members map[string]json.RawMessage
	issues  []fieldIssue
}

func (f *fields) add(name, message string) {
	f.issues = append(f.issues, fieldIssue{f.prefix + name, message})
}

func (f *fields) raw(name string, required bool) (json.RawMessage, bool) {
	if f.members == nil {
		return nil, false
	}
	raw, ok := f.members[name]
	if !ok {
		if required {
			f.add(name, "Required")
		}
		return nil, false
	}
	return raw, true
}

func (f *fields) str(name string, required bool) string {
	raw, ok := f.raw(name, required)
	if !ok {
		return ""
	}
	s, ok := jsonString(raw)
	if !ok {
		f.add(name, "Expected string")
	}
	return s
}

// userHandle reads the user handle in the form UserHandle writes. It is
// required: sign-in is always discoverable, and then WebAuthn returns it.
func (f *fields) userHandle() string {
	raw, ok := f.raw("userHandle", true)
	if !ok {
		return ""
	}
	s, isString := jsonString(raw)
	handle, isBase64URL := decodeBase64URL(s)
	if !isString || !isBase64URL || len(handle) < 1 || len(handle) > userHandleMaxBytes {
		f.add("userHandle", "Expected base64url of 1 to 64 bytes")
		return ""
	}
	return encodeBase64URL(handle)
}

func (f *fields) enum(name string, required bool, allowed []string) string {
	raw, ok := f.raw(name, required)
	if !ok {
		return ""
	}
	s, ok := jsonString(raw)
	if !ok || !slices.Contains(allowed, s) {
		f.add(name, "Invalid enum value")
		return ""
	}
	return s
}

func (f *fields) record(name string) map[string]json.RawMessage {
	raw, ok := f.raw(name, true)
	if !ok {
		return nil
	}
	var out map[string]json.RawMessage
	if json.Unmarshal(raw, &out) != nil || out == nil {
		f.add(name, "Expected object")
		return nil
	}
	return out
}

func (f *fields) enumArray(name string, allowed []string) []string {
	raw, ok := f.raw(name, false)
	if !ok {
		return nil
	}
	var items []json.RawMessage
	if json.Unmarshal(raw, &items) != nil || items == nil {
		f.add(name, "Expected array")
		return nil
	}
	out := make([]string, 0, len(items))
	for _, item := range items {
		s, ok := jsonString(item)
		if !ok || !slices.Contains(allowed, s) {
			f.add(name, "Invalid enum value")
			return nil
		}
		out = append(out, s)
	}
	return out
}

func (f *fields) integer(name string) {
	raw, ok := f.raw(name, false)
	if !ok {
		return
	}
	var n float64
	if len(raw) == 0 || raw[0] == '"' || json.Unmarshal(raw, &n) != nil || n != math.Trunc(n) {
		f.add(name, "Expected integer")
	}
}
