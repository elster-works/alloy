package webauthn

import (
	"bytes"
	"crypto/sha256"
	"time"

	"github.com/elster-works/funkbild/server/internal/httpx"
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

// Credential holds the decoded COSE public key and signature counter for
// the passkey identified by the assertion.
type Credential struct {
	PublicKey []byte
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
	client, err := resp.checkClient(createType, challenge, ctx)
	if err != nil {
		return nil, err
	}
	if err := client.checkTokenBinding("not-supported"); err != nil {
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

	clientDataHash := sha256.Sum256(client.raw)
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
	aaguid := httpx.FormatUUID([16]byte(parsed.aaguid))
	return &Registration{
		CredentialID: encodeBase64URL(parsed.credentialID),
		PublicKey:    parsed.publicKey,
		Counter:      parsed.counter,
		DeviceType:   deviceType,
		BackedUp:     parsed.bs(),
		AAGUID:       string(aaguid[:]),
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
	client, err := resp.checkClient(getType, challenge, ctx)
	if err != nil {
		return nil, err
	}
	if !isBase64URL(resp.AuthenticatorData) {
		return nil, verificationErrorf("Credential response authenticatorData was not a base64url string")
	}
	if !isBase64URL(resp.Signature) {
		return nil, verificationErrorf("Credential response signature was not a base64url string")
	}
	if err := client.checkTokenBinding("notSupported"); err != nil {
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

	clientDataHash := sha256.Sum256(client.raw)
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

	key, used, err := decodeCBORFirst(cred.PublicKey)
	if err != nil || used != len(cred.PublicKey) {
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
