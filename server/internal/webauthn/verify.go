package webauthn

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"time"
)

// Device types, stored in user_passkey.device_type.
const (
	DeviceSingle = "singleDevice"
	DeviceMulti  = "multiDevice"
)

var timeNow = time.Now

// Registration is a verified new credential.
type Registration struct {
	// CredentialID is the authenticator's credential id, base64url without
	// padding (user_passkey.credential_id). It comes from the authenticator
	// data, not from the response's `id`.
	CredentialID string
	// PublicKey is the exact COSE key sent by the authenticator.
	PublicKey []byte
	Counter   uint32
	// DeviceType is DeviceSingle or DeviceMulti, from the backup-eligible
	// flag.
	DeviceType string
	BackedUp   bool
	// AAGUID is the authenticator model, as 8-4-4-4-12 lower-case hex.
	AAGUID string
	// Transports are the response's reported transports; nil when absent.
	Transports   []string
	Format       string
	UserVerified bool
}

// Credential is the stored passkey an assertion is checked against: the
// user_passkey columns credential_id, public_key and counter.
type Credential struct {
	ID        string
	PublicKey string
	Counter   int64
}

// Authentication is a verified assertion.
type Authentication struct {
	// NewCounter is the authenticator's signature counter, to store as the
	// credential's counter.
	NewCounter   uint32
	UserVerified bool
	DeviceType   string
	BackedUp     bool
}

// VerifyRegistration verifies a registration response against the challenge
// it was issued with and the origin and RP ID recorded in it. User presence and
// verification are required. Only SupportedAlgorithms are accepted.
// Failures are *VerificationError.
func VerifyRegistration(resp *RegistrationResponse, challenge string, ctx Context) (*Registration, error) {
	if len(resp.checked()) > 0 {
		return nil, verificationErrorf("Registration response was malformed")
	}
	if resp.ID == "" {
		return nil, verificationErrorf("Missing credential ID")
	}
	if resp.ID != resp.RawID {
		return nil, verificationErrorf("Credential ID was not base64url-encoded")
	}
	if resp.Type != "public-key" {
		return nil, verificationErrorf(`Unexpected credential type, expected "public-key"`)
	}

	client, clientRaw, err := decodeClientData(resp.ClientDataJSON)
	if err != nil {
		return nil, err
	}
	if !jsonEquals(client.typ, "webauthn.create") {
		return nil, verificationErrorf("Unexpected registration response type")
	}
	if !jsonEquals(client.challenge, challenge) {
		return nil, verificationErrorf("Unexpected registration response challenge")
	}
	if !jsonEquals(client.origin, ctx.Origin) {
		return nil, verificationErrorf("Unexpected registration response origin, expected %q", ctx.Origin)
	}
	if err := checkTokenBinding(client.tokenBinding, "present", "supported", "not-supported"); err != nil {
		return nil, err
	}

	attestationRaw, ok := decodeBase64URL(resp.AttestationObject)
	if !ok {
		return nil, verificationErrorf("attestationObject was not base64url")
	}
	attestation, used, err := decodeCBORFirst(attestationRaw)
	if err != nil || used != len(attestationRaw) || attestation.kind != cborMap {
		return nil, verificationErrorf("Attestation object was not a CBOR map")
	}
	fmtValue, _ := attestation.getText("fmt")
	authDataValue, _ := attestation.getText("authData")
	stmt, _ := attestation.getText("attStmt")
	if authDataValue.kind != cborBytes {
		return nil, verificationErrorf("Attestation object had no authenticator data")
	}
	authData := authDataValue.raw
	parsed, err := parseAuthenticatorData(authData)
	if err != nil {
		return nil, err
	}
	if !matchRPID(parsed.rpIDHash, ctx.RPID) {
		return nil, verificationErrorf("Unexpected RP ID hash")
	}
	if !parsed.up() {
		return nil, verificationErrorf("User presence was required, but user was not present")
	}
	if !parsed.uv() {
		return nil, verificationErrorf("User verification was required, but user could not be verified")
	}
	if len(parsed.credentialID) == 0 {
		return nil, verificationErrorf("No credential ID was provided by authenticator")
	}

	clientDataHash := sha256.Sum256(clientRaw)
	format, _ := fmtValue.text()
	verified, err := verifyAttestation(format, attestationInput{
		stmt:           stmt,
		authData:       authData,
		clientDataHash: clientDataHash[:],
		parsed:         parsed,
		now:            timeNow(),
	})
	if err != nil {
		return nil, err
	}
	if !verified {
		return nil, verificationErrorf("Passkey registration failed.")
	}
	deviceType, err := backupFlags(parsed)
	if err != nil {
		return nil, err
	}
	return &Registration{
		CredentialID: encodeBase64URL(parsed.credentialID),
		PublicKey:    parsed.publicKey,
		Counter:      parsed.counter,
		DeviceType:   deviceType,
		BackedUp:     parsed.bs(),
		AAGUID:       formatAAGUID(parsed.aaguid),
		Transports:   resp.Transports,
		Format:       format,
		UserVerified: parsed.uv(),
	}, nil
}

// VerifyAuthentication verifies an assertion against the challenge it was
// issued with, the origin and RP ID recorded in it, and the stored credential
// whose id matches resp.ID. User verification is required.
func VerifyAuthentication(resp *AuthenticationResponse, challenge string, ctx Context, cred Credential) (*Authentication, error) {
	if len(resp.checked()) > 0 {
		return nil, verificationErrorf("Authentication response was malformed")
	}
	if resp.ID == "" {
		return nil, verificationErrorf("Missing credential ID")
	}
	if resp.ID != resp.RawID {
		return nil, verificationErrorf("Credential ID was not base64url-encoded")
	}
	if resp.Type != "public-key" {
		return nil, verificationErrorf(`Unexpected credential type, expected "public-key"`)
	}

	client, clientRaw, err := decodeClientData(resp.ClientDataJSON)
	if err != nil {
		return nil, err
	}
	if !jsonEquals(client.typ, "webauthn.get") {
		return nil, verificationErrorf("Unexpected authentication response type")
	}
	if !jsonEquals(client.challenge, challenge) {
		return nil, verificationErrorf("Unexpected authentication response challenge")
	}
	// No top origin is expected: a cross-origin assertion is refused when
	// the browser names its top origin (Safari does not, and passes), and a
	// top origin without crossOrigin violates the spec.
	if jsonTruthy(client.topOrigin) {
		if jsonTruthy(client.crossOrigin) {
			return nil, verificationErrorf("Detected cross-origin authentication response")
		}
		return nil, verificationErrorf("Unexpected top origin within a non-cross-origin authentication response")
	}
	if !jsonEquals(client.origin, ctx.Origin) {
		return nil, verificationErrorf("Unexpected authentication response origin, expected %q", ctx.Origin)
	}
	if !isBase64URL(resp.AuthenticatorData) {
		return nil, verificationErrorf("Credential response authenticatorData was not a base64url string")
	}
	if !isBase64URL(resp.Signature) {
		return nil, verificationErrorf("Credential response signature was not a base64url string")
	}
	if err := checkTokenBinding(client.tokenBinding, "present", "supported", "notSupported"); err != nil {
		return nil, err
	}

	authData, ok := decodeBase64URL(resp.AuthenticatorData)
	if !ok {
		return nil, verificationErrorf("Credential response authenticatorData was not a base64url string")
	}
	parsed, err := parseAuthenticatorData(authData)
	if err != nil {
		return nil, err
	}
	if !matchRPID(parsed.rpIDHash, ctx.RPID) {
		return nil, verificationErrorf("Unexpected RP ID hash")
	}
	if !parsed.up() {
		return nil, verificationErrorf("User not present during authentication")
	}
	if !parsed.uv() {
		return nil, verificationErrorf("User verification required, but user could not be verified")
	}

	clientDataHash := sha256.Sum256(clientRaw)
	signed := concat(authData, clientDataHash[:])
	signature, ok := decodeBase64URL(resp.Signature)
	if !ok {
		return nil, verificationErrorf("Credential response signature was not a base64url string")
	}

	// A counter that does not move past the stored one means a cloned
	// authenticator, or one used without going through this site. Both zero
	// means the authenticator keeps no counter, which passkeys commonly do.
	counter := int64(parsed.counter)
	if (counter > 0 || cred.Counter > 0) && counter <= cred.Counter {
		return nil, verificationErrorf("Response counter value %d was lower than expected %d", counter, cred.Counter)
	}

	publicKey, err := decodeStoredPublicKey(cred.PublicKey)
	if err != nil {
		return nil, err
	}
	key, used, err := decodeCBORFirst(publicKey)
	if err != nil || used != len(publicKey) {
		return nil, verificationErrorf("Stored credential public key was not valid CBOR")
	}
	credential, err := parseCredentialKey(key)
	if err != nil {
		return nil, err
	}
	deviceType, err := backupFlags(parsed)
	if err != nil {
		return nil, err
	}
	if !credential.verify(signature, signed) {
		return nil, verificationErrorf("Passkey sign-in failed.")
	}
	return &Authentication{
		NewCounter:   parsed.counter,
		UserVerified: parsed.uv(),
		DeviceType:   deviceType,
		BackedUp:     parsed.bs(),
	}, nil
}

// decodeStoredPublicKey reads user_passkey.public_key: unpadded URL-safe
// alphabet only.
func decodeStoredPublicKey(s string) ([]byte, error) {
	out, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return nil, verificationErrorf("Invalid base64url")
	}
	return out, nil
}

func matchRPID(hash []byte, rpID string) bool {
	want := sha256.Sum256([]byte(rpID))
	return bytes.Equal(hash, want[:])
}

// backupFlags ports parseBackupFlags: a credential that is not backup
// eligible cannot be backed up.
func backupFlags(a authenticatorData) (string, error) {
	if !a.be() {
		if a.bs() {
			return "", verificationErrorf("Single-device credential indicated that it was backed up, which should be impossible.")
		}
		return DeviceSingle, nil
	}
	return DeviceMulti, nil
}

func formatAAGUID(b []byte) string {
	h := hex.EncodeToString(b)
	return h[0:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:32]
}
