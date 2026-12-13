package webauthn

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"encoding/binary"
	"encoding/json"
	"math/big"
	"testing"
	"time"
)

// A software authenticator for tests: it makes registration and assertion
// responses the way a browser and authenticator would.

// tmap is a CBOR map with keys and values interleaved, in order.
type tmap []any

// rawCBOR is spliced into an encoding as is.
type rawCBOR []byte

// cb encodes test values as canonical CBOR.
func cb(v any) []byte {
	head := func(major byte, n uint64) []byte {
		m := major << 5
		switch {
		case n < 24:
			return []byte{m | byte(n)}
		case n <= 0xff:
			return []byte{m | 24, byte(n)}
		case n <= 0xffff:
			return binary.BigEndian.AppendUint16([]byte{m | 25}, uint16(n))
		case n <= 0xffffffff:
			return binary.BigEndian.AppendUint32([]byte{m | 26}, uint32(n))
		}
		return binary.BigEndian.AppendUint64([]byte{m | 27}, n)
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
	case []any:
		out := head(4, uint64(len(x)))
		for _, item := range x {
			out = append(out, cb(item)...)
		}
		return out
	case tmap:
		out := head(5, uint64(len(x)/2))
		for _, item := range x {
			out = append(out, cb(item)...)
		}
		return out
	case bool:
		if x {
			return []byte{0xf5}
		}
		return []byte{0xf4}
	case nil:
		return []byte{0xf6}
	case rawCBOR:
		return x
	}
	panic("cb: unsupported type")
}

type softAuthenticator struct {
	alg     int
	signer  crypto.Signer
	credID  []byte
	aaguid  []byte
	counter uint32
	flags   byte
	// coseOverride replaces the encoded public key in authenticator data.
	coseOverride []byte
}

const defaultFlags = flagUserPresent | flagUserVerified | flagBackupEligible | flagBackupState

func newAuthenticator(t testing.TB, alg int) *softAuthenticator {
	t.Helper()
	var signer crypto.Signer
	var err error
	switch alg {
	case AlgES256:
		signer, err = ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	case AlgEdDSA:
		_, signer, err = ed25519.GenerateKey(rand.Reader)
	case AlgRS256:
		signer, err = rsa.GenerateKey(rand.Reader, 2048)
	default:
		t.Fatalf("unsupported alg %d", alg)
	}
	if err != nil {
		t.Fatal(err)
	}
	id := make([]byte, 16)
	_, _ = rand.Read(id)
	return &softAuthenticator{
		alg:    alg,
		signer: signer,
		credID: id,
		aaguid: []byte{0xad, 0xce, 0x00, 0x02, 0x35, 0xbc, 0xc6, 0x0a, 0x64, 0x8b, 0x0b, 0x25, 0xf1, 0xf0, 0x55, 0x03},
		flags:  defaultFlags,
	}
}

func (a *softAuthenticator) coseKey() []byte {
	if a.coseOverride != nil {
		return a.coseOverride
	}
	switch pub := a.signer.Public().(type) {
	case *ecdsa.PublicKey:
		crv := coseCrvP256
		size := (pub.Curve.Params().BitSize + 7) / 8
		return cb(tmap{coseKeyKty, coseKtyEC2, coseKeyAlg, a.alg, coseKeyCrv, crv,
			coseKeyX, pub.X.FillBytes(make([]byte, size)), coseKeyY, pub.Y.FillBytes(make([]byte, size))})
	case ed25519.PublicKey:
		return cb(tmap{coseKeyKty, coseKtyOKP, coseKeyAlg, a.alg, coseKeyCrv, coseCrvEd25519, coseKeyX, []byte(pub)})
	case *rsa.PublicKey:
		return cb(tmap{coseKeyKty, coseKtyRSA, coseKeyAlg, a.alg, coseKeyCrv, pub.N.Bytes(), coseKeyX, big.NewInt(int64(pub.E)).Bytes()})
	}
	panic("unreachable")
}

func (a *softAuthenticator) storedKey() string { return encodeBase64URL(a.coseKey()) }

// sign signs data with the authenticator's algorithm, ECDSA in ASN.1 form.
func (a *softAuthenticator) sign(data []byte) []byte {
	return signWith(a.signer, a.alg, data)
}

func signWith(signer crypto.Signer, alg int, data []byte) []byte {
	if key, ok := signer.(ed25519.PrivateKey); ok {
		return ed25519.Sign(key, data)
	}
	sum := sha256.Sum256(data)
	sig, err := signer.Sign(rand.Reader, sum[:], crypto.SHA256)
	if err != nil {
		panic(err)
	}
	return sig
}

func (a *softAuthenticator) authData(rpID string, attested bool, ext []byte) []byte {
	rpHash := sha256.Sum256([]byte(rpID))
	flags := a.flags
	if attested {
		flags |= flagAttestedData
	}
	if ext != nil {
		flags |= flagExtensionData
	}
	out := append([]byte{}, rpHash[:]...)
	out = append(out, flags)
	out = binary.BigEndian.AppendUint32(out, a.counter)
	if attested {
		out = append(out, a.aaguid...)
		out = binary.BigEndian.AppendUint16(out, uint16(len(a.credID)))
		out = append(out, a.credID...)
		out = append(out, a.coseKey()...)
	}
	return append(out, ext...)
}

type clientDataFields map[string]any

func clientDataJSON(typ, challenge, origin string, extra clientDataFields) []byte {
	fields := map[string]any{"type": typ, "challenge": challenge, "origin": origin, "crossOrigin": false}
	for k, v := range extra {
		if v == nil {
			delete(fields, k)
			continue
		}
		fields[k] = v
	}
	out, _ := json.Marshal(fields)
	return out
}

// registration describes one registration response to build.
type registration struct {
	challenge string
	ctx       Context
	client    clientDataFields
	// attObj replaces the attestation object; authData replaces the
	// authenticator data inside the default one.
	attObj   []byte
	authData []byte
	format   string
	attStmt  any
	// packedSelf signs a packed self-attestation.
	packedSelf bool
	transports []string
}

func (a *softAuthenticator) register(t testing.TB, r registration) *RegistrationResponse {
	t.Helper()
	clientJSON := clientDataJSON("webauthn.create", r.challenge, r.ctx.Origin, r.client)
	authData := r.authData
	if authData == nil {
		authData = a.authData(r.ctx.RPID, true, nil)
	}
	attObj := r.attObj
	if attObj == nil {
		format := r.format
		if format == "" {
			format = "none"
		}
		var stmt any = tmap{}
		if r.attStmt != nil {
			stmt = r.attStmt
		}
		if r.packedSelf {
			format = "packed"
			clientHash := sha256.Sum256(clientJSON)
			sig := a.sign(append(append([]byte{}, authData...), clientHash[:]...))
			stmt = tmap{"alg", a.alg, "sig", sig}
		}
		attObj = cb(tmap{"fmt", format, "attStmt", stmt, "authData", authData})
	}
	id := encodeBase64URL(a.credID)
	body := map[string]any{
		"id": id, "rawId": id, "type": "public-key", "clientExtensionResults": map[string]any{},
		"response": map[string]any{
			"clientDataJSON":    encodeBase64URL(clientJSON),
			"attestationObject": encodeBase64URL(attObj),
		},
	}
	if r.transports != nil {
		body["response"].(map[string]any)["transports"] = r.transports
	}
	return decodeRegistration(t, body)
}

func decodeRegistration(t testing.TB, body any) *RegistrationResponse {
	t.Helper()
	raw, _ := json.Marshal(body)
	var resp RegistrationResponse
	if err := json.Unmarshal(raw, &resp); err != nil {
		t.Fatal(err)
	}
	return &resp
}

// assertion describes one assertion response to build.
type assertion struct {
	challenge string
	ctx       Context
	client    clientDataFields
	authData  []byte
	// tamper changes the signature after signing.
	tamper func([]byte) []byte
	// signer replaces the authenticator's key.
	signer crypto.Signer
	ext    []byte
}

func (a *softAuthenticator) assert(t testing.TB, s assertion) *AuthenticationResponse {
	t.Helper()
	clientJSON := clientDataJSON("webauthn.get", s.challenge, s.ctx.Origin, s.client)
	authData := s.authData
	if authData == nil {
		authData = a.authData(s.ctx.RPID, false, s.ext)
	}
	clientHash := sha256.Sum256(clientJSON)
	signed := append(append([]byte{}, authData...), clientHash[:]...)
	var sig []byte
	if s.signer != nil {
		sig = signWith(s.signer, a.alg, signed)
	} else {
		sig = a.sign(signed)
	}
	if s.tamper != nil {
		sig = s.tamper(sig)
	}
	id := encodeBase64URL(a.credID)
	return decodeAuthentication(t, map[string]any{
		"id": id, "rawId": id, "type": "public-key", "clientExtensionResults": map[string]any{},
		"response": map[string]any{
			"clientDataJSON":    encodeBase64URL(clientJSON),
			"authenticatorData": encodeBase64URL(authData),
			"signature":         encodeBase64URL(sig),
			"userHandle":        encodeBase64URL([]byte("user")),
		},
	})
}

func decodeAuthentication(t testing.TB, body any) *AuthenticationResponse {
	t.Helper()
	raw, _ := json.Marshal(body)
	var resp AuthenticationResponse
	if err := json.Unmarshal(raw, &resp); err != nil {
		t.Fatal(err)
	}
	return &resp
}

// attestationCert makes a self-signed packed attestation certificate.
func attestationCert(t testing.TB, mutate func(*x509.Certificate)) (*ecdsa.PrivateKey, []byte) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject: pkix.Name{
			Country: []string{"US"}, Organization: []string{"Test Vendor"},
			OrganizationalUnit: []string{"Authenticator Attestation"}, CommonName: "Test Authenticator",
		},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		BasicConstraintsValid: true,
	}
	if mutate != nil {
		mutate(tmpl)
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return key, der
}

func aaguidExtension(aaguid []byte) pkix.Extension {
	value, _ := asn1.Marshal(aaguid)
	return pkix.Extension{Id: oidFIDOGenCEAAGUID, Value: value}
}
