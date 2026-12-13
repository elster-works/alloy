package webauthn

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"math/big"
)

// COSE key parameters and algorithm identifiers
// (https://www.iana.org/assignments/cose/cose.xhtml).
const (
	coseKeyKty = 1
	coseKeyAlg = 3
	coseKeyCrv = -1 // also RSA n
	coseKeyX   = -2 // also RSA e
	coseKeyY   = -3

	coseKtyOKP     = 1
	coseKtyEC2     = 2
	coseKtyRSA     = 3
	coseCrvP256    = 1
	coseCrvEd25519 = 6

	AlgES256 = -7
	AlgEdDSA = -8
	AlgRS256 = -257
)

// SupportedAlgorithms is the registration preference order.
var SupportedAlgorithms = []int{AlgEdDSA, AlgES256, AlgRS256}

// Packed attestation certificates may use a different signing algorithm
// from the passkey they certify.
var certificateAlgorithms = map[int64]x509.SignatureAlgorithm{
	AlgES256: x509.ECDSAWithSHA256, -35: x509.ECDSAWithSHA384, -36: x509.ECDSAWithSHA512,
	AlgEdDSA: x509.PureEd25519,
	AlgRS256: x509.SHA256WithRSA, -258: x509.SHA384WithRSA, -259: x509.SHA512WithRSA,
	-37: x509.SHA256WithRSAPSS, -38: x509.SHA384WithRSAPSS, -39: x509.SHA512WithRSAPSS,
}

type credentialKey struct {
	alg int
	pub crypto.PublicKey
}

func isNumber(v cborValue, n int64) bool { return v.kind == cborNumber && v.num == n }

// Parse the same key formats at registration and sign-in. A key must be
// usable for its declared algorithm before it can be saved.
func parseCredentialKey(key cborValue) (credentialKey, error) {
	alg, ok := key.getInt(coseKeyAlg)
	if !ok || alg.kind != cborNumber {
		return credentialKey{}, verificationErrorf("Credential public key was missing numeric alg")
	}
	kty, _ := key.getInt(coseKeyKty)
	crv, _ := key.getInt(coseKeyCrv)
	x, _ := key.getInt(coseKeyX)
	switch alg.num {
	case AlgES256:
		y, _ := key.getInt(coseKeyY)
		if isNumber(kty, coseKtyEC2) && isNumber(crv, coseCrvP256) && x.kind == cborBytes && y.kind == cborBytes && len(x.raw) == 32 && len(y.raw) == 32 {
			point := append(append([]byte{4}, x.raw...), y.raw...)
			if pub, err := ecdsa.ParseUncompressedPublicKey(elliptic.P256(), point); err == nil {
				return credentialKey{AlgES256, pub}, nil
			}
		}
	case AlgEdDSA:
		if isNumber(kty, coseKtyOKP) && isNumber(crv, coseCrvEd25519) && x.kind == cborBytes && len(x.raw) == ed25519.PublicKeySize {
			return credentialKey{AlgEdDSA, ed25519.PublicKey(x.raw)}, nil
		}
	case AlgRS256:
		if isNumber(kty, coseKtyRSA) && crv.kind == cborBytes && x.kind == cborBytes {
			n := new(big.Int).SetBytes(crv.raw)
			e := new(big.Int).SetBytes(x.raw)
			if n.Sign() > 0 && e.IsInt64() && e.Int64() >= 3 && e.Int64() <= 1<<31-1 && e.Bit(0) == 1 {
				return credentialKey{AlgRS256, &rsa.PublicKey{N: n, E: int(e.Int64())}}, nil
			}
		}
	default:
		return credentialKey{}, verificationErrorf("Unexpected public key alg %v", alg.num)
	}
	return credentialKey{}, verificationErrorf("Invalid credential public key for algorithm %v", alg.num)
}

func (k credentialKey) verify(signature, data []byte) bool {
	switch pub := k.pub.(type) {
	case *ecdsa.PublicKey:
		sum := sha256.Sum256(data)
		return ecdsa.VerifyASN1(pub, sum[:], signature)
	case *rsa.PublicKey:
		sum := sha256.Sum256(data)
		return rsa.VerifyPKCS1v15(pub, crypto.SHA256, sum[:], signature) == nil
	case ed25519.PublicKey:
		return ed25519.Verify(pub, data, signature)
	}
	return false
}
