package webauthn

import (
	"crypto/rand"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"
)

const (
	// RPName is the relying-party name shown by authenticators.
	RPName = "Funkbild"
	// RegistrationTTL and AuthenticationTTL are how long a started ceremony
	// stays valid.
	RegistrationTTL   = 15 * time.Minute
	AuthenticationTTL = 5 * time.Minute

	// Challenge purposes and the identifier of discoverable sign-ins, as
	// stored in auth_challenge.
	PurposeRegistration      = "passkey-registration"
	PurposeAuthentication    = "passkey-authentication"
	DiscoverableIdentifier   = "discoverable"
	ceremonyTimeoutMillis    = 60000
	challengeBytes           = 32
	userHandleMaxBytes       = 64 // the WebAuthn limit
	publicKeyCredentialType  = "public-key"
	userVerificationRequired = "required"
)

// RegistrationOptions is PublicKeyCredentialCreationOptionsJSON, the
// `options` member of WebAuthnRegistrationOptions.
type RegistrationOptions struct {
	Challenge              string                 `json:"challenge"`
	RP                     RelyingParty           `json:"rp"`
	User                   UserEntity             `json:"user"`
	PubKeyCredParams       []CredentialParameter  `json:"pubKeyCredParams"`
	Timeout                int                    `json:"timeout"`
	Attestation            string                 `json:"attestation"`
	ExcludeCredentials     []CredentialDescriptor `json:"excludeCredentials"`
	AuthenticatorSelection AuthenticatorSelection `json:"authenticatorSelection"`
	Extensions             RegistrationExtensions `json:"extensions"`
	Hints                  []string               `json:"hints"`
}

type RelyingParty struct {
	Name string `json:"name"`
	ID   string `json:"id"`
}

type UserEntity struct {
	// ID is the UserHandle.
	ID          string `json:"id"`
	Name        string `json:"name"`
	DisplayName string `json:"displayName"`
}

type CredentialParameter struct {
	Alg  int    `json:"alg"`
	Type string `json:"type"`
}

type CredentialDescriptor struct {
	ID string `json:"id"`
	// Transports is absent when the stored row has none, and an empty list
	// when it lists only unknown transports.
	Transports *[]string `json:"transports,omitempty"`
	Type       string    `json:"type"`
}

type AuthenticatorSelection struct {
	ResidentKey        string `json:"residentKey"`
	RequireResidentKey bool   `json:"requireResidentKey"`
	UserVerification   string `json:"userVerification"`
}

type RegistrationExtensions struct {
	CredProps bool `json:"credProps"`
}

// AuthenticationOptions is PublicKeyCredentialRequestOptionsJSON for a
// discoverable sign-in: no allowCredentials, so the authenticator offers the
// passkeys it holds for the RP ID.
type AuthenticationOptions struct {
	RPID             string `json:"rpId"`
	Challenge        string `json:"challenge"`
	Timeout          int    `json:"timeout"`
	UserVerification string `json:"userVerification"`
}

// User is the account a registration is for. Sign-up passes the id the
// account will get and the requested username.
type User struct {
	ID       string
	Username string
}

// ExistingCredential is a passkey the user already has, excluded from a new
// registration: user_passkey.credential_id and user_passkey.transports.
type ExistingCredential struct {
	ID         string
	Transports *string
}

// UserHandle is the WebAuthn user handle of an account: base64url (no
// padding) of the UTF-8 user id.
func UserHandle(userID string) string { return encodeBase64URL([]byte(userID)) }

// NewChallenge returns a fresh random challenge: 32 bytes, base64url.
func NewChallenge() string {
	b := make([]byte, challengeBytes)
	_, _ = rand.Read(b)
	return encodeBase64URL(b)
}

// NewRegistrationOptions builds registration options: resident key and user
// verification required, attestation "none", the user's existing passkeys
// excluded. The challenge to store is the result's Challenge.
func NewRegistrationOptions(ctx Context, user User, existing []ExistingCredential) (*RegistrationOptions, error) {
	exclude := make([]CredentialDescriptor, 0, len(existing))
	for _, cred := range existing {
		if !isBase64URL(cred.ID) {
			return nil, fmt.Errorf("webauthn: excludeCredential id %q is not a valid base64url string", cred.ID)
		}
		exclude = append(exclude, CredentialDescriptor{
			ID:         strings.ReplaceAll(cred.ID, "=", ""),
			Transports: ParseStoredTransports(cred.Transports),
			Type:       publicKeyCredentialType,
		})
	}
	params := make([]CredentialParameter, 0, len(SupportedAlgorithms))
	for _, alg := range SupportedAlgorithms {
		params = append(params, CredentialParameter{Alg: alg, Type: publicKeyCredentialType})
	}
	return &RegistrationOptions{
		Challenge: NewChallenge(),
		RP:        RelyingParty{Name: RPName, ID: ctx.RPID},
		User: UserEntity{
			ID:          UserHandle(user.ID),
			Name:        user.Username,
			DisplayName: user.Username,
		},
		PubKeyCredParams:   params,
		Timeout:            ceremonyTimeoutMillis,
		Attestation:        "none",
		ExcludeCredentials: exclude,
		AuthenticatorSelection: AuthenticatorSelection{
			ResidentKey:        "required",
			RequireResidentKey: true,
			UserVerification:   userVerificationRequired,
		},
		Extensions: RegistrationExtensions{CredProps: true},
		Hints:      []string{},
	}, nil
}

// NewAuthenticationOptions builds discoverable sign-in options with user
// verification required. The challenge to store is the result's Challenge.
func NewAuthenticationOptions(ctx Context) *AuthenticationOptions {
	return &AuthenticationOptions{
		RPID:             ctx.RPID,
		Challenge:        NewChallenge(),
		Timeout:          ceremonyTimeoutMillis,
		UserVerification: userVerificationRequired,
	}
}

// ParseStoredTransports reads user_passkey.transports: comma-separated,
// trimmed, unknown entries dropped. Nil for a null or empty column.
func ParseStoredTransports(column *string) *[]string {
	if column == nil || *column == "" {
		return nil
	}
	out := []string{}
	for _, part := range strings.Split(*column, ",") {
		part = strings.TrimSpace(part)
		if slices.Contains(Transports, part) {
			out = append(out, part)
		}
	}
	return &out
}

// RegistrationPayload is the auth_challenge payload of a registration.
// Sign-up carries Username and the AccountID the account will get, with
// FirstAdmin during setup or the LinkID of an invite. Adding a passkey to an
// account carries UserID, with the LinkID of the account's passkey link or the
// RecoveryHash of its recovery key.
type RegistrationPayload struct {
	AccountID    *string `json:"accountId,omitempty"`
	FirstAdmin   *bool   `json:"firstAdmin,omitempty"`
	LinkID       *string `json:"linkId,omitempty"`
	RecoveryHash *string `json:"recoveryHash,omitempty"`
	UserID       *string `json:"userId,omitempty"`
	Username     *string `json:"username,omitempty"`
	Context
}

// ParseRegistrationPayload reads a registration challenge's payload.
func ParseRegistrationPayload(payload []byte) (RegistrationPayload, error) {
	var out RegistrationPayload
	ctx, members, err := parseContext(payload)
	if err != nil {
		return out, err
	}
	out.Context = ctx
	for name, dst := range map[string]**string{
		"accountId": &out.AccountID, "linkId": &out.LinkID, "recoveryHash": &out.RecoveryHash,
		"userId": &out.UserID, "username": &out.Username,
	} {
		raw, ok := members[name]
		if !ok {
			continue
		}
		s, ok := jsonString(raw)
		if !ok {
			return out, ErrInvalidChallengePayload
		}
		*dst = &s
	}
	if raw, ok := members["firstAdmin"]; ok {
		var b bool
		if json.Unmarshal(raw, &b) != nil || string(raw) == "null" {
			return out, ErrInvalidChallengePayload
		}
		out.FirstAdmin = &b
	}
	return out, nil
}

// ParseContext reads the ceremony context out of a passkey challenge's
// payload.
func ParseContext(payload []byte) (Context, error) {
	ctx, _, err := parseContext(payload)
	return ctx, err
}

func parseContext(payload []byte) (Context, map[string]json.RawMessage, error) {
	var members map[string]json.RawMessage
	if json.Unmarshal(payload, &members) != nil || members == nil {
		return Context{}, nil, ErrInvalidChallengePayload
	}
	origin, ok1 := jsonString(members["webAuthnOrigin"])
	rpID, ok2 := jsonString(members["webAuthnRpId"])
	if !ok1 || !ok2 {
		return Context{}, nil, ErrInvalidChallengePayload
	}
	return Context{Origin: origin, RPID: rpID}, members, nil
}
