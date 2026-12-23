package testutil

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"testing"
)

// Authenticator is a software ES256 authenticator with "none" attestation.
// It builds browser responses independently of the server's WebAuthn code.
type Authenticator struct {
	origin       string
	key          *ecdsa.PrivateKey
	CredentialID []byte
	// UserHandle is options.user.id of the last registration, which Assert
	// returns. An authenticator keeps one per passkey.
	UserHandle string
	counter    uint32
}

// NewAuthenticator creates a fresh credential for a page on origin.
func NewAuthenticator(t testing.TB, origin string) *Authenticator {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	id := make([]byte, 16)
	rand.Read(id) //nolint:errcheck
	return &Authenticator{origin: origin, key: key, CredentialID: id}
}

// ID is the credential id in the form the server stores.
func (a *Authenticator) ID() string { return b64(a.CredentialID) }

func b64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

// cborMap is a CBOR map with keys and values interleaved, in order.
type cborMap []any

func cbor(v any) []byte {
	head := func(major byte, n uint64) []byte {
		m := major << 5
		switch {
		case n < 24:
			return []byte{m | byte(n)}
		case n <= 0xff:
			return []byte{m | 24, byte(n)}
		case n <= 0xffff:
			return binary.BigEndian.AppendUint16([]byte{m | 25}, uint16(n))
		}
		return binary.BigEndian.AppendUint32([]byte{m | 26}, uint32(n))
	}
	switch x := v.(type) {
	case int:
		if x < 0 {
			return head(1, uint64(-x-1))
		}
		return head(0, uint64(x))
	case []byte:
		return append(head(2, uint64(len(x))), x...)
	case string:
		return append(head(3, uint64(len(x))), x...)
	case cborMap:
		out := head(5, uint64(len(x)/2))
		for _, item := range x {
			out = append(out, cbor(item)...)
		}
		return out
	}
	panic("cbor: unsupported type")
}

// COSEKey returns the public key in the format stored for a passkey.
func (a *Authenticator) COSEKey() []byte {
	pub := a.key.PublicKey
	// kty EC2, alg ES256, crv P-256, x, y.
	return cbor(cborMap{1, 2, 3, -7, -1, 1, -2, pub.X.FillBytes(make([]byte, 32)), -3, pub.Y.FillBytes(make([]byte, 32))})
}

const (
	flagUP = 0x01
	flagUV = 0x04
	flagBE = 0x08
	flagBS = 0x10
	flagAT = 0x40
)

func (a *Authenticator) authData(rp string, attested bool) []byte {
	hash := sha256.Sum256([]byte(rp))
	flags := byte(flagUP | flagUV | flagBE | flagBS)
	if attested {
		flags |= flagAT
	}
	out := append(append([]byte{}, hash[:]...), flags)
	out = binary.BigEndian.AppendUint32(out, a.counter)
	if attested {
		out = append(out, make([]byte, 16)...)
		out = binary.BigEndian.AppendUint16(out, uint16(len(a.CredentialID)))
		out = append(out, a.CredentialID...)
		out = append(out, a.COSEKey()...)
	}
	return out
}

func clientData(typ, challenge, origin string) []byte {
	raw, _ := json.Marshal(map[string]any{"type": typ, "challenge": challenge, "origin": origin, "crossOrigin": false})
	return raw
}

// Ceremony is a started registration or authentication as the server
// returned it.
type Ceremony struct {
	ChallengeID string `json:"challengeId"`
	Options     struct {
		Challenge string `json:"challenge"`
		RPID      string `json:"rpId"`
		RP        struct {
			ID string `json:"id"`
		} `json:"rp"`
		User struct {
			ID string `json:"id"`
		} `json:"user"`
		ExcludeCredentials []struct {
			ID string `json:"id"`
		} `json:"excludeCredentials"`
	} `json:"options"`
}

// ReadCeremony requires the response to contain a started ceremony.
func ReadCeremony(t testing.TB, res *Response) Ceremony {
	t.Helper()
	var c Ceremony
	res.JSON(t, &c)
	if c.ChallengeID == "" || c.Options.Challenge == "" {
		t.Fatalf("no ceremony in %s", res.Body)
	}
	return c
}

// Register answers registration options.
func (a *Authenticator) Register(c Ceremony) map[string]any {
	a.UserHandle = c.Options.User.ID
	return map[string]any{
		"challengeId": c.ChallengeID,
		"response":    a.RegistrationResponse(c.Options.RP.ID, c.Options.Challenge),
	}
}

// RegistrationResponse is the credential returned by navigator.credentials.create.
func (a *Authenticator) RegistrationResponse(rpID, challenge string) map[string]any {
	attObj := cbor(cborMap{"fmt", "none", "attStmt", cborMap{}, "authData", a.authData(rpID, true)})
	return map[string]any{
		"id": a.ID(), "rawId": a.ID(), "type": "public-key", "clientExtensionResults": map[string]any{},
		"response": map[string]any{
			"clientDataJSON":    b64(clientData("webauthn.create", challenge, a.origin)),
			"attestationObject": b64(attObj),
			"transports":        []string{"internal", "hybrid"},
		},
	}
}

// Assert answers authentication options, moving the signature counter on.
func (a *Authenticator) Assert(t testing.TB, c Ceremony) map[string]any {
	t.Helper()
	a.counter++
	authData := a.authData(c.Options.RPID, false)
	clientJSON := clientData("webauthn.get", c.Options.Challenge, a.origin)
	clientHash := sha256.Sum256(clientJSON)
	digest := sha256.Sum256(append(append([]byte{}, authData...), clientHash[:]...))
	sig, err := ecdsa.SignASN1(rand.Reader, a.key, digest[:])
	if err != nil {
		t.Fatal(err)
	}
	return map[string]any{
		"challengeId": c.ChallengeID,
		"response": map[string]any{
			"id": a.ID(), "rawId": a.ID(), "type": "public-key", "clientExtensionResults": map[string]any{},
			"response": map[string]any{
				"clientDataJSON":    b64(clientJSON),
				"authenticatorData": b64(authData),
				"signature":         b64(sig),
				"userHandle":        a.UserHandle,
			},
		},
	}
}
