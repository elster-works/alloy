package webauthn

import (
	"encoding/binary"
)

// Authenticator data flag bits (WebAuthn §6.1).
const (
	flagUserPresent    = 1 << 0
	flagUserVerified   = 1 << 2
	flagBackupEligible = 1 << 3
	flagBackupState    = 1 << 4
	flagAttestedData   = 1 << 6
	flagExtensionData  = 1 << 7
)

// authenticatorData is parsed authenticator data. The slices alias the input.
type authenticatorData struct {
	rpIDHash []byte
	flags    byte
	counter  uint32
	// Present only with the attested-credential-data flag.
	aaguid       []byte
	credentialID []byte
	publicKey    []byte
	key          credentialKey
}

func (a authenticatorData) up() bool { return a.flags&flagUserPresent != 0 }
func (a authenticatorData) uv() bool { return a.flags&flagUserVerified != 0 }
func (a authenticatorData) be() bool { return a.flags&flagBackupEligible != 0 }
func (a authenticatorData) bs() bool { return a.flags&flagBackupState != 0 }

func parseAuthenticatorData(data []byte) (authenticatorData, error) {
	var out authenticatorData
	if len(data) < 37 {
		return out, verificationErrorf("Authenticator data was %d bytes, expected at least 37 bytes", len(data))
	}
	out.rpIDHash = data[0:32]
	out.flags = data[32]
	out.counter = binary.BigEndian.Uint32(data[33:37])
	pointer := 37

	if out.flags&flagAttestedData != 0 {
		if len(data)-pointer < 18 {
			return out, verificationErrorf("Authenticator data was too short for attested credential data")
		}
		out.aaguid = data[pointer : pointer+16]
		pointer += 16
		idLen := int(binary.BigEndian.Uint16(data[pointer:]))
		pointer += 2
		if idLen > len(data)-pointer {
			return out, verificationErrorf("Credential ID ran past the end of authenticator data")
		}
		out.credentialID = data[pointer : pointer+idLen]
		pointer += idLen

		key, used, err := decodeCBORFirst(data[pointer:])
		if err != nil {
			return out, verificationErrorf("Credential public key was not valid CBOR")
		}
		out.key, err = parseCredentialKey(key)
		if err != nil {
			return out, err
		}
		out.publicKey = data[pointer : pointer+used]
		pointer += used
	}

	if out.flags&flagExtensionData != 0 {
		if pointer >= len(data) {
			return out, verificationErrorf("Error decoding authenticator extensions: no data")
		}
		ext, used, err := decodeCBORFirst(data[pointer:])
		if err != nil {
			return out, verificationErrorf("Error decoding authenticator extensions: %v", err)
		}
		if ext.kind != cborMap {
			return out, verificationErrorf("Authenticator extension data was not a map")
		}
		pointer += used
	}

	// The pointer must land exactly at the end, otherwise too much data was
	// sent.
	if len(data) != pointer {
		return out, verificationErrorf("Leftover bytes detected while parsing authenticator data")
	}
	return out, nil
}
