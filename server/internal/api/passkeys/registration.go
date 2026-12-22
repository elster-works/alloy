// Package passkeys shares the WebAuthn registration ceremony between the
// sign-in and account security handlers. Each handler checks the verified
// payload against its own flow before changing an account.
package passkeys

import (
	"cmp"
	"context"
	"errors"

	"github.com/elster-works/funkbild/server/internal/db"
	"github.com/elster-works/funkbild/server/internal/httpx"
	"github.com/elster-works/funkbild/server/internal/webauthn"
)

// Registration is the WebAuthnRegistrationOptions response.
type Registration struct {
	ChallengeID string                        `json:"challengeId"`
	Options     *webauthn.RegistrationOptions `json:"options"`
}

// Start ties existing accounts' challenges to their user id so deleting the
// account removes the challenge. Sign-up only has the requested username.
func Start(ctx context.Context, q db.Querier, challenges *webauthn.Challenges,
	options *webauthn.RegistrationOptions, payload webauthn.RegistrationPayload,
) (Registration, error) {
	userID, identifier := "", options.User.Name
	if payload.UserID != nil {
		userID, identifier = *payload.UserID, *payload.UserID
	}
	id, err := challenges.Insert(ctx, q, webauthn.NewChallengeRow{
		Purpose:    webauthn.PurposeRegistration,
		Identifier: identifier,
		Challenge:  options.Challenge,
		Payload:    payload,
		UserID:     userID,
		TTL:        webauthn.RegistrationTTL,
	})
	if err != nil {
		return Registration{}, err
	}
	return Registration{ChallengeID: id, Options: options}, nil
}

// Finish consumes the challenge before verification, so a failed attempt
// always requires new options. Use the origin and RP ID stored at creation.
func Finish(ctx context.Context, q db.Querier, challenges *webauthn.Challenges,
	id string, response *webauthn.RegistrationResponse,
) (webauthn.Registration, webauthn.RegistrationPayload, error) {
	var none webauthn.Registration
	var empty webauthn.RegistrationPayload
	ch, err := challenges.Consume(ctx, q, webauthn.ChallengeMatch{
		Purpose: webauthn.PurposeRegistration, ID: id,
	})
	if errors.Is(err, webauthn.ErrChallengeExpired) {
		return none, empty, httpx.BadRequest("Passkey registration expired. Try again.").WithCode("passkey_challenge_expired")
	}
	if err != nil {
		return none, empty, err
	}
	ceremony, err := webauthn.ParseContext(ch.Payload)
	if err != nil {
		return none, empty, httpx.BadRequest("Passkey challenge payload is invalid.").WithCause(err)
	}
	reg, err := webauthn.VerifyRegistration(response, ch.Challenge, ceremony)
	if err != nil {
		return none, empty, VerificationFailed(err)
	}
	payload, err := webauthn.ParseRegistrationPayload(ch.Payload)
	if err != nil {
		return none, empty, httpx.BadRequest("Passkey registration payload is invalid.").WithCause(err)
	}
	return *reg, payload, nil
}

// VerificationFailed maps registration and sign-in failures to the API error.
func VerificationFailed(err error) error {
	if ve, ok := errors.AsType[*webauthn.VerificationError](err); ok {
		message := cmp.Or(ve.Reason, "Passkey verification failed.")
		return httpx.BadRequest(message).WithCode("passkey_verification_failed").WithCause(err)
	}
	return err
}
