package webauthn

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/asn1"
	"encoding/json"
	"errors"
	"math/big"
	"strings"
	"testing"
)

var testCtx = Context{Origin: "https://alloy.example", RPID: "alloy.example"}

const testChallenge = "dGVzdC1jaGFsbGVuZ2UtdGVzdC1jaGFsbGVuZ2UtMDE"

func mustVerifyRegistration(t *testing.T, resp *RegistrationResponse) *Registration {
	t.Helper()
	reg, err := VerifyRegistration(resp, testChallenge, testCtx)
	if err != nil {
		t.Fatalf("VerifyRegistration: %v", err)
	}
	return reg
}

func expectVerificationError(t *testing.T, err error, contains string) {
	t.Helper()
	if err == nil {
		t.Fatalf("expected a verification error containing %q, got nil", contains)
	}
	if !errors.Is(err, ErrVerificationFailed) {
		t.Fatalf("error %v is not ErrVerificationFailed", err)
	}
	if !strings.Contains(err.Error(), contains) {
		t.Fatalf("error %q does not contain %q", err, contains)
	}
}

func TestRegisterAndAuthenticateEveryAlgorithm(t *testing.T) {
	for _, alg := range []int{AlgES256, AlgEdDSA, AlgRS256} {
		for _, packed := range []bool{false, true} {
			a := newAuthenticator(t, alg)
			a.counter = 0
			reg := mustVerifyRegistration(t, a.register(t, registration{
				challenge: testChallenge, ctx: testCtx, packedSelf: packed,
				transports: []string{"internal", "hybrid"},
			}))
			if reg.CredentialID != encodeBase64URL(a.credID) {
				t.Fatalf("credential id %q", reg.CredentialID)
			}
			if !bytes.Equal(reg.PublicKey, a.coseKey()) {
				t.Fatalf("public key differs from the canonical COSE key")
			}
			if reg.DeviceType != DeviceMulti || !reg.BackedUp || !reg.UserVerified {
				t.Fatalf("flags: %+v", reg)
			}
			if reg.AAGUID != "adce0002-35bc-c60a-648b-0b25f1f05503" {
				t.Fatalf("aaguid %q", reg.AAGUID)
			}
			if got := strings.Join(reg.Transports, ","); got != "internal,hybrid" {
				t.Fatalf("transports %v", got)
			}
			if want := map[bool]string{false: "none", true: "packed"}[packed]; reg.Format != want {
				t.Fatalf("format %q", reg.Format)
			}

			cred := Credential{ID: reg.CredentialID, PublicKey: encodeBase64URL(reg.PublicKey), Counter: int64(reg.Counter)}
			a.counter = 7
			auth, err := VerifyAuthentication(a.assert(t, assertion{challenge: testChallenge, ctx: testCtx}), testChallenge, testCtx, cred)
			if err != nil {
				t.Fatalf("alg %d: VerifyAuthentication: %v", alg, err)
			}
			if auth.NewCounter != 7 || !auth.UserVerified || auth.DeviceType != DeviceMulti || !auth.BackedUp {
				t.Fatalf("authentication %+v", auth)
			}
		}
	}
}

func flipLastByte(sig []byte) []byte {
	out := bytes.Clone(sig)
	out[len(out)-1] ^= 1
	return out
}

func TestRegistrationRejections(t *testing.T) {
	cases := []struct {
		name   string
		build  func(t *testing.T, a *softAuthenticator) *RegistrationResponse
		reason string
	}{
		{"empty id", func(t *testing.T, a *softAuthenticator) *RegistrationResponse {
			r := a.register(t, registration{challenge: testChallenge, ctx: testCtx})
			r.ID, r.RawID = "", ""
			return r
		}, "Missing credential ID"},
		{"id differs from rawId", func(t *testing.T, a *softAuthenticator) *RegistrationResponse {
			r := a.register(t, registration{challenge: testChallenge, ctx: testCtx})
			r.RawID = "AAAA"
			return r
		}, "Credential ID was not base64url-encoded"},
		{"malformed body", func(t *testing.T, a *softAuthenticator) *RegistrationResponse {
			return decodeRegistration(t, map[string]any{"id": "a", "rawId": "a", "type": "public-key"})
		}, "malformed"},
		{"clientDataJSON type", func(t *testing.T, a *softAuthenticator) *RegistrationResponse {
			return a.register(t, registration{challenge: testChallenge, ctx: testCtx, client: clientDataFields{"type": "webauthn.get"}})
		}, "Unexpected registration response type"},
		{"challenge", func(t *testing.T, a *softAuthenticator) *RegistrationResponse {
			return a.register(t, registration{challenge: "other", ctx: testCtx})
		}, "Unexpected registration response challenge"},
		{"origin", func(t *testing.T, a *softAuthenticator) *RegistrationResponse {
			return a.register(t, registration{challenge: testChallenge, ctx: Context{Origin: "https://evil.example", RPID: testCtx.RPID}})
		}, "Unexpected registration response origin"},
		{"token binding not an object", func(t *testing.T, a *softAuthenticator) *RegistrationResponse {
			return a.register(t, registration{challenge: testChallenge, ctx: testCtx, client: clientDataFields{"tokenBinding": "present"}})
		}, "Unexpected value for TokenBinding"},
		{"token binding status spelled for authentication", func(t *testing.T, a *softAuthenticator) *RegistrationResponse {
			return a.register(t, registration{challenge: testChallenge, ctx: testCtx, client: clientDataFields{"tokenBinding": map[string]any{"status": "notSupported"}}})
		}, "Unexpected tokenBinding.status value"},
		{"attestation object not base64url", func(t *testing.T, a *softAuthenticator) *RegistrationResponse {
			r := a.register(t, registration{challenge: testChallenge, ctx: testCtx})
			r.AttestationObject = "%%%"
			return r
		}, "attestationObject was not base64url"},
		{"attestation object not a map", func(t *testing.T, a *softAuthenticator) *RegistrationResponse {
			return a.register(t, registration{challenge: testChallenge, ctx: testCtx, attObj: cb([]any{1})})
		}, "Attestation object was not a CBOR map"},
		{"authenticator data too short", func(t *testing.T, a *softAuthenticator) *RegistrationResponse {
			return a.register(t, registration{challenge: testChallenge, ctx: testCtx, authData: make([]byte, 36)})
		}, "expected at least 37 bytes"},
		{"rp id", func(t *testing.T, a *softAuthenticator) *RegistrationResponse {
			return a.register(t, registration{challenge: testChallenge, ctx: testCtx, authData: a.authData("evil.example", true, nil)})
		}, "Unexpected RP ID hash"},
		{"user not present", func(t *testing.T, a *softAuthenticator) *RegistrationResponse {
			a.flags &^= flagUserPresent
			return a.register(t, registration{challenge: testChallenge, ctx: testCtx})
		}, "User presence was required"},
		{"user not verified", func(t *testing.T, a *softAuthenticator) *RegistrationResponse {
			a.flags &^= flagUserVerified
			return a.register(t, registration{challenge: testChallenge, ctx: testCtx})
		}, "User verification was required"},
		{"no attested credential data", func(t *testing.T, a *softAuthenticator) *RegistrationResponse {
			return a.register(t, registration{challenge: testChallenge, ctx: testCtx, authData: a.authData(testCtx.RPID, false, nil)})
		}, "No credential ID was provided by authenticator"},
		{"credential id past the end", func(t *testing.T, a *softAuthenticator) *RegistrationResponse {
			data := a.authData(testCtx.RPID, true, nil)
			data[53], data[54] = 0xff, 0xff
			return a.register(t, registration{challenge: testChallenge, ctx: testCtx, authData: data})
		}, "Credential ID ran past"},
		{"unsupported algorithm", func(t *testing.T, a *softAuthenticator) *RegistrationResponse {
			a.coseOverride = cb(tmap{coseKeyKty, coseKtyEC2, coseKeyAlg, -35})
			return a.register(t, registration{challenge: testChallenge, ctx: testCtx})
		}, "Unexpected public key alg -35"},
		{"ML-DSA algorithm", func(t *testing.T, a *softAuthenticator) *RegistrationResponse {
			a.coseOverride = cb(tmap{coseKeyKty, 7, coseKeyAlg, -48, coseKeyCrv, make([]byte, 32)})
			return a.register(t, registration{challenge: testChallenge, ctx: testCtx})
		}, "Unexpected public key alg -48"},
		{"alg not a number", func(t *testing.T, a *softAuthenticator) *RegistrationResponse {
			a.coseOverride = cb(tmap{coseKeyKty, coseKtyOKP, coseKeyAlg, "EdDSA", coseKeyCrv, coseCrvEd25519, coseKeyX, make([]byte, 32)})
			return a.register(t, registration{challenge: testChallenge, ctx: testCtx})
		}, "missing numeric alg"},
		{"backed up single-device credential", func(t *testing.T, a *softAuthenticator) *RegistrationResponse {
			a.flags = flagUserPresent | flagUserVerified | flagBackupState
			return a.register(t, registration{challenge: testChallenge, ctx: testCtx})
		}, "Single-device credential indicated that it was backed up"},
		{"leftover bytes", func(t *testing.T, a *softAuthenticator) *RegistrationResponse {
			return a.register(t, registration{challenge: testChallenge, ctx: testCtx, authData: append(a.authData(testCtx.RPID, true, nil), 0)})
		}, "Leftover bytes"},
		{"non-canonical CBOR length in the key", func(t *testing.T, a *softAuthenticator) *RegistrationResponse {
			// x as a byte string with a 16-bit length header (0x59 0x00 0x20):
			// A 32-byte coordinate needs only an 8-bit length.
			pub := a.signer.Public().(*ecdsa.PublicKey)
			a.coseOverride = append(cb(tmap{coseKeyKty, coseKtyEC2, coseKeyAlg, AlgES256, coseKeyCrv, coseCrvP256, coseKeyY, pub.Y.FillBytes(make([]byte, 32))})[:0:0],
				append([]byte{0xa5, 0x01, 0x02, 0x03, 0x26, 0x20, 0x01, 0x21, 0x59, 0x00, 0x20}, append(pub.X.FillBytes(make([]byte, 32)), append([]byte{0x22, 0x58, 0x20}, pub.Y.FillBytes(make([]byte, 32))...)...)...)...)
			return a.register(t, registration{challenge: testChallenge, ctx: testCtx})
		}, "not valid CBOR"},
		{"duplicate map key in the key", func(t *testing.T, a *softAuthenticator) *RegistrationResponse {
			a.coseOverride = cb(tmap{coseKeyKty, coseKtyOKP, coseKeyKty, coseKtyOKP})
			return a.register(t, registration{challenge: testChallenge, ctx: testCtx})
		}, "not valid CBOR"},
		{"none with a statement", func(t *testing.T, a *softAuthenticator) *RegistrationResponse {
			return a.register(t, registration{challenge: testChallenge, ctx: testCtx, attStmt: tmap{"sig", []byte{1}}})
		}, "None attestation had unexpected attestation statement"},
		{"none with a null statement", func(t *testing.T, a *softAuthenticator) *RegistrationResponse {
			return a.register(t, registration{challenge: testChallenge, ctx: testCtx, attStmt: rawCBOR{0xf6}})
		}, "no attestation statement"},
		{"unported format", func(t *testing.T, a *softAuthenticator) *RegistrationResponse {
			return a.register(t, registration{challenge: testChallenge, ctx: testCtx, format: "tpm"})
		}, "Unsupported Attestation Format: tpm"},
		{"packed without alg", func(t *testing.T, a *softAuthenticator) *RegistrationResponse {
			return a.register(t, registration{challenge: testChallenge, ctx: testCtx, format: "packed", attStmt: tmap{"sig", []byte{1}}})
		}, "did not contain alg"},
		{"packed without sig", func(t *testing.T, a *softAuthenticator) *RegistrationResponse {
			return a.register(t, registration{challenge: testChallenge, ctx: testCtx, format: "packed", attStmt: tmap{"alg", AlgES256}})
		}, "No attestation signature"},
		{"packed with an unknown alg", func(t *testing.T, a *softAuthenticator) *RegistrationResponse {
			return a.register(t, registration{challenge: testChallenge, ctx: testCtx, format: "packed", attStmt: tmap{"alg", -1, "sig", []byte{1}}})
		}, "invalid alg"},
		{"packed self attestation with a bad signature", func(t *testing.T, a *softAuthenticator) *RegistrationResponse {
			b := newAuthenticator(t, AlgES256)
			sig := b.sign([]byte("unrelated"))
			return a.register(t, registration{challenge: testChallenge, ctx: testCtx, format: "packed", attStmt: tmap{"alg", AlgES256, "sig", sig}})
		}, "Passkey registration failed."},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			a := newAuthenticator(t, AlgES256)
			_, err := VerifyRegistration(tc.build(t, a), testChallenge, testCtx)
			expectVerificationError(t, err, tc.reason)
		})
	}
}

func TestRegistrationOptions(t *testing.T) {
	t.Run("token binding statuses", func(t *testing.T) {
		for _, status := range []string{"present", "supported", "not-supported"} {
			a := newAuthenticator(t, AlgES256)
			mustVerifyRegistration(t, a.register(t, registration{challenge: testChallenge, ctx: testCtx,
				client: clientDataFields{"tokenBinding": map[string]any{"status": status}}}))
		}
	})
	t.Run("falsy token binding is ignored", func(t *testing.T) {
		a := newAuthenticator(t, AlgES256)
		mustVerifyRegistration(t, a.register(t, registration{challenge: testChallenge, ctx: testCtx, client: clientDataFields{"tokenBinding": ""}}))
	})
	t.Run("padded base64url", func(t *testing.T) {
		a := newAuthenticator(t, AlgES256)
		r := a.register(t, registration{challenge: testChallenge, ctx: testCtx})
		for len(r.AttestationObject)%4 != 0 {
			r.AttestationObject += "="
		}
		mustVerifyRegistration(t, r)
	})
	t.Run("byte order mark before clientDataJSON", func(t *testing.T) {
		a := newAuthenticator(t, AlgES256)
		r := a.register(t, registration{challenge: testChallenge, ctx: testCtx})
		raw, _ := decodeBase64URL(r.ClientDataJSON)
		withBOM := append([]byte{0xef, 0xbb, 0xbf}, raw...)
		r.ClientDataJSON = encodeBase64URL(withBOM)
		mustVerifyRegistration(t, r)
	})
	t.Run("extension data", func(t *testing.T) {
		a := newAuthenticator(t, AlgES256)
		data := append(a.authData(testCtx.RPID, true, nil), cb(tmap{"credProtect", 2})...)
		data[32] |= flagExtensionData
		mustVerifyRegistration(t, a.register(t, registration{challenge: testChallenge, ctx: testCtx, authData: data}))
	})
	t.Run("extension data that is not a map", func(t *testing.T) {
		a := newAuthenticator(t, AlgES256)
		data := append(a.authData(testCtx.RPID, true, nil), cb(7)...)
		data[32] |= flagExtensionData
		_, err := VerifyRegistration(a.register(t, registration{challenge: testChallenge, ctx: testCtx, authData: data}), testChallenge, testCtx)
		expectVerificationError(t, err, "extension data was not a map")
	})
	t.Run("single-device credential", func(t *testing.T) {
		a := newAuthenticator(t, AlgES256)
		a.flags = flagUserPresent | flagUserVerified
		reg := mustVerifyRegistration(t, a.register(t, registration{challenge: testChallenge, ctx: testCtx}))
		if reg.DeviceType != DeviceSingle || reg.BackedUp {
			t.Fatalf("%+v", reg)
		}
		if reg.Transports != nil {
			t.Fatalf("transports should be nil")
		}
	})

}

func TestPackedFullAndU2FAttestation(t *testing.T) {
	newAttested := func(t *testing.T, mutate func(*x509.Certificate)) (*softAuthenticator, *ecdsa.PrivateKey, []byte) {
		a := newAuthenticator(t, AlgES256)
		key, der := attestationCert(t, mutate)
		return a, key, der
	}
	packed := func(t *testing.T, a *softAuthenticator, key *ecdsa.PrivateKey, der []byte) *RegistrationResponse {
		clientJSON := clientDataJSON("webauthn.create", testChallenge, testCtx.Origin, nil)
		authData := a.authData(testCtx.RPID, true, nil)
		clientHash := sha256.Sum256(clientJSON)
		sig := signWith(key, AlgES256, append(bytes.Clone(authData), clientHash[:]...))
		return a.register(t, registration{challenge: testChallenge, ctx: testCtx, format: "packed",
			attStmt: tmap{"alg", AlgES256, "sig", sig, "x5c", []any{der}}})
	}
	t.Run("packed full", func(t *testing.T) {
		a, key, der := newAttested(t, func(c *x509.Certificate) {
			c.ExtraExtensions = append(c.ExtraExtensions, aaguidExtension(make([]byte, 16)))
		})
		a.aaguid = make([]byte, 16)
		reg := mustVerifyRegistration(t, packed(t, a, key, der))
		if reg.Format != "packed" {
			t.Fatal(reg.Format)
		}
	})
	failures := []struct {
		name   string
		mutate func(*x509.Certificate)
		reason string
	}{
		{"wrong OU", func(c *x509.Certificate) { c.Subject.OrganizationalUnit = []string{"Other"} }, `OU was not "Authenticator Attestation"`},
		{"no CN", func(c *x509.Certificate) { c.Subject.CommonName = "" }, "CN was empty"},
		{"no O", func(c *x509.Certificate) { c.Subject.Organization = nil }, "O was empty"},
		{"bad C", func(c *x509.Certificate) { c.Subject.Country = []string{"USA"} }, "C was not two-character"},
		{"CA", func(c *x509.Certificate) { c.IsCA = true }, "basic constraints CA"},
		{"expired", func(c *x509.Certificate) {
			c.NotAfter = c.NotBefore.Add(1)
		}, "not good after"},
		{"aaguid extension mismatch", func(c *x509.Certificate) {
			c.ExtraExtensions = append(c.ExtraExtensions, aaguidExtension(bytes.Repeat([]byte{9}, 16)))
		}, "id-fido-gen-ce-aaguid"},
	}
	for _, tc := range failures {
		t.Run(tc.name, func(t *testing.T) {
			a, key, der := newAttested(t, tc.mutate)
			_, err := VerifyRegistration(packed(t, a, key, der), testChallenge, testCtx)
			expectVerificationError(t, err, tc.reason)
		})
	}
	t.Run("packed full with a wrong signature", func(t *testing.T) {
		a, _, der := newAttested(t, nil)
		other, _ := attestationCert(t, nil)
		_, err := VerifyRegistration(packed(t, a, other, der), testChallenge, testCtx)
		expectVerificationError(t, err, "Passkey registration failed.")
	})

	u2f := func(t *testing.T, a *softAuthenticator, key *ecdsa.PrivateKey, der []byte) *RegistrationResponse {
		clientJSON := clientDataJSON("webauthn.create", testChallenge, testCtx.Origin, nil)
		clientHash := sha256.Sum256(clientJSON)
		rpHash := sha256.Sum256([]byte(testCtx.RPID))
		pub := a.signer.Public().(*ecdsa.PublicKey)
		point := append([]byte{4}, append(pub.X.FillBytes(make([]byte, 32)), pub.Y.FillBytes(make([]byte, 32))...)...)
		signed := concat([]byte{0}, rpHash[:], clientHash[:], a.credID, point)
		sig := signWith(key, AlgES256, signed)
		return a.register(t, registration{challenge: testChallenge, ctx: testCtx, format: "fido-u2f",
			attStmt: tmap{"sig", sig, "x5c", []any{der}}})
	}
	t.Run("fido-u2f", func(t *testing.T) {
		a, key, der := newAttested(t, nil)
		a.aaguid = make([]byte, 16)
		mustVerifyRegistration(t, u2f(t, a, key, der))
	})
	t.Run("fido-u2f with a non-zero aaguid", func(t *testing.T) {
		a, key, der := newAttested(t, nil)
		_, err := VerifyRegistration(u2f(t, a, key, der), testChallenge, testCtx)
		expectVerificationError(t, err, "AAGUID was not expected value")
	})
	t.Run("fido-u2f without a certificate", func(t *testing.T) {
		a := newAuthenticator(t, AlgES256)
		a.aaguid = make([]byte, 16)
		_, err := VerifyRegistration(a.register(t, registration{challenge: testChallenge, ctx: testCtx, format: "fido-u2f",
			attStmt: tmap{"sig", []byte{1}}}), testChallenge, testCtx)
		expectVerificationError(t, err, "No attestation certificate")
	})
}

func TestAuthenticationRejections(t *testing.T) {
	cases := []struct {
		name    string
		counter int64 // stored
		build   func(t *testing.T, a *softAuthenticator) *AuthenticationResponse
		reason  string
	}{
		{"empty id", 0, func(t *testing.T, a *softAuthenticator) *AuthenticationResponse {
			r := a.assert(t, assertion{challenge: testChallenge, ctx: testCtx})
			r.ID, r.RawID = "", ""
			return r
		}, "Missing credential ID"},
		{"id differs from rawId", 0, func(t *testing.T, a *softAuthenticator) *AuthenticationResponse {
			r := a.assert(t, assertion{challenge: testChallenge, ctx: testCtx})
			r.RawID = "AAAA"
			return r
		}, "not base64url-encoded"},
		{"malformed body", 0, func(t *testing.T, a *softAuthenticator) *AuthenticationResponse {
			return decodeAuthentication(t, map[string]any{"id": 1})
		}, "malformed"},
		{"clientDataJSON type", 0, func(t *testing.T, a *softAuthenticator) *AuthenticationResponse {
			return a.assert(t, assertion{challenge: testChallenge, ctx: testCtx, client: clientDataFields{"type": "webauthn.create"}})
		}, "Unexpected authentication response type"},
		{"challenge", 0, func(t *testing.T, a *softAuthenticator) *AuthenticationResponse {
			return a.assert(t, assertion{challenge: "other", ctx: testCtx})
		}, "Unexpected authentication response challenge"},
		{"cross-origin with a top origin", 0, func(t *testing.T, a *softAuthenticator) *AuthenticationResponse {
			return a.assert(t, assertion{challenge: testChallenge, ctx: testCtx, client: clientDataFields{"crossOrigin": true, "topOrigin": "https://top.example"}})
		}, "Detected cross-origin"},
		{"top origin without cross-origin", 0, func(t *testing.T, a *softAuthenticator) *AuthenticationResponse {
			return a.assert(t, assertion{challenge: testChallenge, ctx: testCtx, client: clientDataFields{"topOrigin": "https://top.example"}})
		}, "Unexpected top origin"},
		{"origin", 0, func(t *testing.T, a *softAuthenticator) *AuthenticationResponse {
			return a.assert(t, assertion{challenge: testChallenge, ctx: Context{Origin: "https://evil.example", RPID: testCtx.RPID}})
		}, "Unexpected authentication response origin"},
		{"authenticatorData not base64url", 0, func(t *testing.T, a *softAuthenticator) *AuthenticationResponse {
			r := a.assert(t, assertion{challenge: testChallenge, ctx: testCtx})
			r.AuthenticatorData = "ab+c"
			return r
		}, "authenticatorData was not a base64url string"},
		{"signature not base64url", 0, func(t *testing.T, a *softAuthenticator) *AuthenticationResponse {
			r := a.assert(t, assertion{challenge: testChallenge, ctx: testCtx})
			r.Signature = "ab/c"
			return r
		}, "signature was not a base64url string"},
		{"token binding status spelled for registration", 0, func(t *testing.T, a *softAuthenticator) *AuthenticationResponse {
			return a.assert(t, assertion{challenge: testChallenge, ctx: testCtx, client: clientDataFields{"tokenBinding": map[string]any{"status": "not-supported"}}})
		}, "Unexpected tokenBinding.status value"},
		{"rp id", 0, func(t *testing.T, a *softAuthenticator) *AuthenticationResponse {
			return a.assert(t, assertion{challenge: testChallenge, ctx: testCtx, authData: a.authData("evil.example", false, nil)})
		}, "Unexpected RP ID hash"},
		{"user not present", 0, func(t *testing.T, a *softAuthenticator) *AuthenticationResponse {
			a.flags &^= flagUserPresent
			return a.assert(t, assertion{challenge: testChallenge, ctx: testCtx})
		}, "User not present"},
		{"user not verified", 0, func(t *testing.T, a *softAuthenticator) *AuthenticationResponse {
			a.flags &^= flagUserVerified
			return a.assert(t, assertion{challenge: testChallenge, ctx: testCtx})
		}, "User verification required"},
		{"counter did not move", 5, func(t *testing.T, a *softAuthenticator) *AuthenticationResponse {
			a.counter = 5
			return a.assert(t, assertion{challenge: testChallenge, ctx: testCtx})
		}, "Response counter value 5 was lower than expected 5"},
		{"counter went back to zero", 5, func(t *testing.T, a *softAuthenticator) *AuthenticationResponse {
			a.counter = 0
			return a.assert(t, assertion{challenge: testChallenge, ctx: testCtx})
		}, "Response counter value 0 was lower than expected 5"},
		{"backed up single-device credential", 0, func(t *testing.T, a *softAuthenticator) *AuthenticationResponse {
			a.flags = flagUserPresent | flagUserVerified | flagBackupState
			return a.assert(t, assertion{challenge: testChallenge, ctx: testCtx})
		}, "Single-device credential"},
		{"wrong key", 0, func(t *testing.T, a *softAuthenticator) *AuthenticationResponse {
			return a.assert(t, assertion{challenge: testChallenge, ctx: testCtx, signer: newAuthenticator(t, AlgES256).signer})
		}, "Passkey sign-in failed."},
		{"signature not ASN.1", 0, func(t *testing.T, a *softAuthenticator) *AuthenticationResponse {
			return a.assert(t, assertion{challenge: testChallenge, ctx: testCtx, tamper: func([]byte) []byte { return make([]byte, 64) }})
		}, "Passkey sign-in failed."},
		{"signature component too long", 0, func(t *testing.T, a *softAuthenticator) *AuthenticationResponse {
			return a.assert(t, assertion{challenge: testChallenge, ctx: testCtx, tamper: func([]byte) []byte {
				out, _ := asn1.Marshal(struct{ R, S *big.Int }{new(big.Int).Lsh(big.NewInt(1), 300), big.NewInt(1)})
				return out
			}})
		}, "Passkey sign-in failed."},
		{"attested data that does not parse", 0, func(t *testing.T, a *softAuthenticator) *AuthenticationResponse {
			data := a.authData(testCtx.RPID, false, nil)
			data[32] |= flagAttestedData
			return a.assert(t, assertion{challenge: testChallenge, ctx: testCtx, authData: data})
		}, "too short for attested credential data"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			a := newAuthenticator(t, AlgES256)
			a.counter = 10
			cred := Credential{ID: encodeBase64URL(a.credID), PublicKey: a.storedKey(), Counter: tc.counter}
			_, err := VerifyAuthentication(tc.build(t, a), testChallenge, testCtx, cred)
			expectVerificationError(t, err, tc.reason)
		})
	}

	t.Run("corrupt stored key", func(t *testing.T) {
		a := newAuthenticator(t, AlgES256)
		for _, stored := range []string{"not base64!", encodeBase64URL([]byte{0xff}), encodeBase64URL(cb(tmap{coseKeyKty, coseKtyEC2}))} {
			_, err := VerifyAuthentication(a.assert(t, assertion{challenge: testChallenge, ctx: testCtx}), testChallenge, testCtx,
				Credential{ID: encodeBase64URL(a.credID), PublicKey: stored})
			if !errors.Is(err, ErrVerificationFailed) {
				t.Fatalf("stored %q: %v", stored, err)
			}
		}
	})
}

func TestAuthenticationCounterRules(t *testing.T) {
	cases := []struct {
		stored int64
		next   uint32
		ok     bool
	}{
		{0, 0, true},  // no counter kept: always fine
		{0, 1, true},  // first use
		{5, 6, true},  // moved forward
		{5, 5, false}, // replayed
		{5, 4, false}, // went back
		{5, 0, false}, // stopped counting
	}
	for _, tc := range cases {
		a := newAuthenticator(t, AlgEdDSA)
		a.counter = tc.next
		cred := Credential{ID: encodeBase64URL(a.credID), PublicKey: a.storedKey(), Counter: tc.stored}
		auth, err := VerifyAuthentication(a.assert(t, assertion{challenge: testChallenge, ctx: testCtx}), testChallenge, testCtx, cred)
		if (err == nil) != tc.ok {
			t.Fatalf("stored %d next %d: err %v", tc.stored, tc.next, err)
		}
		if err == nil && auth.NewCounter != tc.next {
			t.Fatalf("new counter %d", auth.NewCounter)
		}
	}
}

func TestAuthenticationOptions(t *testing.T) {
	run := func(t *testing.T, s assertion, mutate func(*softAuthenticator)) {
		t.Helper()
		a := newAuthenticator(t, AlgES256)
		a.counter = 1
		if mutate != nil {
			mutate(a)
		}
		s.challenge, s.ctx = testChallenge, testCtx
		cred := Credential{ID: encodeBase64URL(a.credID), PublicKey: a.storedKey()}
		if _, err := VerifyAuthentication(a.assert(t, s), testChallenge, testCtx, cred); err != nil {
			t.Fatal(err)
		}
	}
	t.Run("cross-origin without a top origin", func(t *testing.T) {
		run(t, assertion{client: clientDataFields{"crossOrigin": true}}, nil)
	})
	t.Run("token binding notSupported", func(t *testing.T) {
		run(t, assertion{client: clientDataFields{"tokenBinding": map[string]any{"status": "notSupported"}}}, nil)
	})
	t.Run("extension data", func(t *testing.T) {
		run(t, assertion{ext: cb(tmap{"appid", true})}, nil)
	})
}

func TestVerificationErrorIs(t *testing.T) {
	err := verificationErrorf("x")
	var ve *VerificationError
	if !errors.As(err, &ve) || ve.Reason != "x" || !errors.Is(err, ErrVerificationFailed) {
		t.Fatal(err)
	}
	if errors.Is(ErrChallengeExpired, ErrVerificationFailed) {
		t.Fatal("expired is not a verification failure")
	}
}

func TestResponseValidation(t *testing.T) {
	var body struct {
		Response RegistrationResponse `json:"response"`
	}
	raw := `{"response":{"id":"a","rawId":1,"type":"other","authenticatorAttachment":"x","clientExtensionResults":[],
		"response":{"clientDataJSON":"a","transports":["usb","laser"],"publicKeyAlgorithm":1.5}}}`
	if err := json.Unmarshal([]byte(raw), &body); err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, issue := range body.Response.checked() {
		got[issue.path] = issue.message
	}
	want := map[string]string{
		"rawId": "Expected string", "type": "Invalid enum value", "authenticatorAttachment": "Invalid enum value",
		"clientExtensionResults": "Expected object", "response.attestationObject": "Required",
		"response.transports": "Invalid enum value", "response.publicKeyAlgorithm": "Expected integer",
	}
	if len(got) != len(want) {
		t.Fatalf("issues %v", got)
	}
	for k, v := range want {
		if got[k] != v {
			t.Fatalf("issue %s: %q, want %q (all: %v)", k, got[k], v, got)
		}
	}

	var missing struct {
		Response AuthenticationResponse `json:"response"`
	}
	if err := json.Unmarshal([]byte(`{}`), &missing); err != nil {
		t.Fatal(err)
	}
	if issues := missing.Response.checked(); len(issues) != 1 || issues[0].message != "Required" {
		t.Fatalf("missing response: %v", issues)
	}
	// Keys match exactly: "ID" is not "id".
	resp := decodeAuthentication(t, map[string]any{"ID": "a"})
	found := false
	for _, issue := range resp.checked() {
		found = found || issue.path == "id"
	}
	if !found {
		t.Fatal("id should be reported missing")
	}
}
