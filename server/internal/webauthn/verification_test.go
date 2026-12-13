package webauthn

import (
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"
)

// Fixed authenticator responses cover valid credentials and malformed inputs.
type verificationVector struct {
	Name       string              `json:"name"`
	Kind       string              `json:"kind"` // registration | authentication
	Challenge  string              `json:"challenge"`
	Origin     string              `json:"origin"`
	RPID       string              `json:"rpId"`
	Response   json.RawMessage     `json:"response"`
	Credential *testCredentialData `json:"credential,omitempty"`
	Want       verificationResult  `json:"want"`
}

type testCredentialData struct {
	ID        string `json:"id"`
	PublicKey string `json:"publicKey"`
	Counter   int64  `json:"counter"`
}

type verificationResult struct {
	OK           bool    `json:"ok"`
	Error        string  `json:"error,omitempty"`
	CredentialID string  `json:"credentialId,omitempty"`
	PublicKey    string  `json:"publicKey,omitempty"`
	Counter      uint32  `json:"counter,omitempty"`
	DeviceType   string  `json:"deviceType,omitempty"`
	BackedUp     bool    `json:"backedUp,omitempty"`
	AAGUID       string  `json:"aaguid,omitempty"`
	Transports   *string `json:"transports,omitempty"`
	Format       string  `json:"fmt,omitempty"`
	NewCounter   uint32  `json:"newCounter,omitempty"`
}

func TestVerificationVectors(t *testing.T) {
	raw, err := os.ReadFile("testdata/verification.json")
	if err != nil {
		t.Fatal(err)
	}
	var vectors []verificationVector
	if err := json.Unmarshal(raw, &vectors); err != nil {
		t.Fatal(err)
	}
	for _, v := range vectors {
		t.Run(v.Kind+"/"+v.Name, func(t *testing.T) {
			got := runVector(t, v)
			if got.OK != v.Want.OK || (got.OK && !reflect.DeepEqual(got, v.Want)) {
				t.Fatalf("got %+v, want %+v", got, v.Want)
			}
		})
	}
}

func runVector(t *testing.T, v verificationVector) verificationResult {
	ctx := Context{Origin: v.Origin, RPID: v.RPID}
	if v.Kind == "registration" {
		var resp RegistrationResponse
		if err := json.Unmarshal(v.Response, &resp); err != nil {
			t.Fatal(err)
		}
		reg, err := VerifyRegistration(&resp, v.Challenge, ctx)
		if err != nil {
			return verificationResult{Error: err.Error()}
		}
		// The stored forms: user_passkey.public_key is unpadded base64url,
		// user_passkey.transports a comma-separated list or null.
		var transports *string
		if len(reg.Transports) > 0 {
			joined := strings.Join(reg.Transports, ",")
			transports = &joined
		}
		return verificationResult{
			OK: true, CredentialID: reg.CredentialID, PublicKey: encodeBase64URL(reg.PublicKey), Counter: reg.Counter,
			DeviceType: reg.DeviceType, BackedUp: reg.BackedUp, AAGUID: reg.AAGUID,
			Transports: transports, Format: reg.Format,
		}
	}
	var resp AuthenticationResponse
	if err := json.Unmarshal(v.Response, &resp); err != nil {
		t.Fatal(err)
	}
	cred := Credential{ID: v.Credential.ID, PublicKey: v.Credential.PublicKey, Counter: v.Credential.Counter}
	auth, err := VerifyAuthentication(&resp, v.Challenge, ctx, cred)
	if err != nil {
		return verificationResult{Error: err.Error()}
	}
	return verificationResult{OK: true, NewCounter: auth.NewCounter}
}
