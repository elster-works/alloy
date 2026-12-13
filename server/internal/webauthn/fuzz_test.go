package webauthn

import (
	"encoding/json"
	"testing"
)

func cborSeeds(f *testing.F) {
	a := newAuthenticator(f, AlgES256)
	f.Add(a.authData(testCtx.RPID, true, nil))
	f.Add(a.authData(testCtx.RPID, true, cb(tmap{"credProtect", 2})))
	f.Add(a.authData(testCtx.RPID, false, nil))
	f.Add(cb(tmap{"fmt", "none", "attStmt", tmap{}, "authData", a.authData(testCtx.RPID, true, nil)}))
	f.Add(newAuthenticator(f, AlgRS256).coseKey())
	f.Add(newAuthenticator(f, AlgEdDSA).coseKey())
	f.Add([]byte{0x9b, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff})
	f.Add([]byte{0xf9, 0x7c, 0x00})
	f.Add([]byte{0x7a, 0xff, 0xff, 0xff, 0xff})
}

// FuzzCBOR checks bounds and that the decoded item can stand alone.
func FuzzCBOR(f *testing.F) {
	cborSeeds(f)
	f.Fuzz(func(t *testing.T, data []byte) {
		_, n, err := decodeCBORFirst(data)
		if err != nil {
			return
		}
		if n <= 0 || n > len(data) {
			t.Fatalf("consumed %d of %d", n, len(data))
		}
		if _, used, err := decodeCBORFirst(data[:n]); err != nil || used != n {
			t.Fatalf("invalid item length %d", n)
		}
	})
}

// FuzzAuthenticatorData checks the authenticator data parser and the
// signature path never panic on arbitrary bytes.
func FuzzAuthenticatorData(f *testing.F) {
	cborSeeds(f)
	f.Fuzz(func(t *testing.T, data []byte) {
		parsed, err := parseAuthenticatorData(data)
		if err != nil {
			return
		}
		if parsed.publicKey != nil {
			parsed.key.verify(data, data)
		}
	})
}

// FuzzVerifyRegistration feeds arbitrary attestation objects through the
// whole registration verifier.
func FuzzVerifyRegistration(f *testing.F) {
	cborSeeds(f)
	clientJSON := clientDataJSON("webauthn.create", testChallenge, testCtx.Origin, nil)
	f.Fuzz(func(t *testing.T, attObj []byte) {
		body, _ := json.Marshal(map[string]any{
			"id": "AA", "rawId": "AA", "type": "public-key", "clientExtensionResults": map[string]any{},
			"response": map[string]any{
				"clientDataJSON":    encodeBase64URL(clientJSON),
				"attestationObject": encodeBase64URL(attObj),
			},
		})
		var resp RegistrationResponse
		if err := json.Unmarshal(body, &resp); err != nil {
			t.Fatal(err)
		}
		_, _ = VerifyRegistration(&resp, testChallenge, testCtx)
	})
}
