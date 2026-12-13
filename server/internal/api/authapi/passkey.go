package authapi

import (
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"strings"

	"github.com/zekurio/alloy/server/internal/httpx"
	"github.com/zekurio/alloy/server/internal/identity"
	"github.com/zekurio/alloy/server/internal/webauthn"
)

// Messages of the passkey flows.
const (
	msgRegistrationExpired   = "Passkey registration expired. Try again."
	msgSignInExpired         = "Passkey sign-in expired. Try again."
	msgChallengePayload      = "Passkey challenge payload is invalid."
	msgRegistrationPayload   = "Passkey registration payload is invalid."
	msgPasskeyNotRegistered  = "Passkey is not registered."
	msgInvalidSignUp         = "Invalid registration request."
	msgInvalidRegistration   = "Invalid passkey registration request."
	msgPasskeyVerifyFallback = "Passkey verification failed."
	codeChallengeExpired     = "passkey_challenge_expired"
	codeVerificationFailed   = "passkey_verification_failed"
	codeInvalidRegistration  = "invalid_passkey_registration"
)

// registrationOptions is the WebAuthnRegistrationOptions schema.
type registrationOptions struct {
	ChallengeID string                        `json:"challengeId"`
	Options     *webauthn.RegistrationOptions `json:"options"`
}

// authenticationOptions is the WebAuthnAuthenticationOptions schema.
type authenticationOptions struct {
	ChallengeID string                          `json:"challengeId"`
	Options     *webauthn.AuthenticationOptions `json:"options"`
}

// registrationVerifyRequest is WebAuthnRegistrationVerifyRequest.
type registrationVerifyRequest struct {
	ChallengeID *string                       `json:"challengeId"`
	Response    webauthn.RegistrationResponse `json:"response"`
}

// authenticationVerifyRequest is WebAuthnAuthenticationVerifyRequest.
type authenticationVerifyRequest struct {
	ChallengeID *string                         `json:"challengeId"`
	Response    webauthn.AuthenticationResponse `json:"response"`
}

func validateChallengeID(v *httpx.Validator, id *string) string {
	if id == nil {
		v.Add("challengeId", "Required")
		return ""
	}
	v.Check(httpx.IsUUID(*id), "challengeId", "Invalid uuid")
	return *id
}

func decodeRegistrationVerify(r *http.Request) (string, *webauthn.RegistrationResponse, error) {
	var body registrationVerifyRequest
	if err := httpx.DecodeJSON(r, &body); err != nil {
		return "", nil, err
	}
	v := httpx.NewValidator("request body")
	id := validateChallengeID(v, body.ChallengeID)
	body.Response.Validate(v, "response")
	if err := v.Err(); err != nil {
		return "", nil, err
	}
	return id, &body.Response, nil
}

// ceremonyContext picks the origin and RP ID for a new ceremony from the
// request's Origin header.
func (a *API) ceremonyContext(r *http.Request) (webauthn.Context, error) {
	return webauthn.ChallengeContext(a.publicServerURL, r.Header.Get("Origin"), a.trustedOrigins)
}

func verificationFailed(err error) error {
	var ve *webauthn.VerificationError
	if errors.As(err, &ve) {
		message := ve.Reason
		if message == "" {
			message = msgPasskeyVerifyFallback
		}
		return httpx.BadRequest(message).WithCode(codeVerificationFailed).WithCause(err)
	}
	return err
}

// beginRegistration creates registration options for user, excluding the
// account's existing passkeys, and stores the challenge with payload.
// identifier and userID are stored with the challenge: the username for a
// sign-up (no account yet, userID ""), the account id otherwise.
func (a *API) beginRegistration(ctx context.Context, wctx webauthn.Context, user webauthn.User,
	existing []identity.StoredPasskey, identifier, userID string, payload webauthn.RegistrationPayload,
) (registrationOptions, error) {
	exclude := make([]webauthn.ExistingCredential, 0, len(existing))
	for _, p := range existing {
		var transports *string
		if len(p.Transports) > 0 {
			joined := strings.Join(p.Transports, ",")
			transports = &joined
		}
		exclude = append(exclude, webauthn.ExistingCredential{ID: p.CredentialID, Transports: transports})
	}
	opts, err := webauthn.NewRegistrationOptions(wctx, user, exclude)
	if err != nil {
		return registrationOptions{}, err
	}
	payload.Context = wctx
	id, err := a.challenges.Insert(ctx, a.pool, webauthn.NewChallengeRow{
		Purpose:    webauthn.PurposeRegistration,
		Identifier: identifier,
		Challenge:  opts.Challenge,
		Payload:    payload,
		// Ties a challenge for an existing account to it, so deleting the
		// account removes it. Sign-up has no account yet.
		UserID: userID,
		TTL:    webauthn.RegistrationTTL,
	})
	if err != nil {
		return registrationOptions{}, err
	}
	return registrationOptions{ChallengeID: id, Options: opts}, nil
}

// finishRegistration consumes the registration challenge first, so any
// failure after it means starting over, then verifies the response against
// the origin and RP ID stored with it. It returns the verified credential in
// the form identity stores, and the payload that says which flow started
// the ceremony.
func (a *API) finishRegistration(ctx context.Context, challengeID string, resp *webauthn.RegistrationResponse) (identity.PasskeyCredential, webauthn.RegistrationPayload, error) {
	var none identity.PasskeyCredential
	ch, err := a.challenges.Consume(ctx, a.pool, webauthn.ChallengeMatch{
		Purpose: webauthn.PurposeRegistration, ID: challengeID,
	})
	if errors.Is(err, webauthn.ErrChallengeExpired) {
		return none, webauthn.RegistrationPayload{}, httpx.BadRequest(msgRegistrationExpired).WithCode(codeChallengeExpired)
	}
	if err != nil {
		return none, webauthn.RegistrationPayload{}, err
	}
	wctx, err := webauthn.ParseContext(ch.Payload)
	if err != nil {
		return none, webauthn.RegistrationPayload{}, httpx.BadRequest(msgChallengePayload)
	}
	reg, err := webauthn.VerifyRegistration(resp, ch.Challenge, wctx)
	if err != nil {
		return none, webauthn.RegistrationPayload{}, verificationFailed(err)
	}
	payload, err := webauthn.ParseRegistrationPayload(ch.Payload)
	if err != nil {
		return none, webauthn.RegistrationPayload{}, httpx.BadRequest(msgRegistrationPayload)
	}
	return credentialOf(reg), payload, nil
}

// credentialOf converts a verified registration into the stored form. The
// credential id is the one inside the authenticator data, base64url without
// padding, the form existing rows hold; the `id` the client posted is not
// trusted for this.
func credentialOf(reg *webauthn.Registration) identity.PasskeyCredential {
	return identity.PasskeyCredential{
		CredentialID: reg.CredentialID,
		PublicKey:    reg.PublicKey,
		Counter:      int64(reg.Counter),
		DeviceType:   reg.DeviceType,
		BackedUp:     reg.BackedUp,
		Transports:   reg.Transports,
		AAGUID:       reg.AAGUID,
	}
}

// present is JavaScript truthiness for an optional payload string.
func present(s *string) bool { return s != nil && *s != "" }

func value(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// Sign-up.

type startPasskeySignUpRequest struct {
	Username *string `json:"username"`
	Invite   *string `json:"invite"`
}

func (a *API) hasSetupAccess(r *http.Request) bool {
	return a.identity.HasSetupAccess(readCookie(r, identity.SetupAccessCookie))
}

func (a *API) startPasskeySignUp(w http.ResponseWriter, r *http.Request) error {
	var body startPasskeySignUpRequest
	if err := httpx.DecodeJSON(r, &body); err != nil {
		return err
	}
	v := httpx.NewValidator("request body")
	username := requiredTrimmed(v, "username", body.Username)
	invite := ""
	if body.Invite != nil {
		invite = strings.TrimSpace(*body.Invite)
		v.Check(invite != "", "invite", "Must not be empty")
	}
	if err := v.Err(); err != nil {
		return err
	}
	ctx := r.Context()
	plan, err := a.identity.PrepareSignUp(ctx, username, invite, a.hasSetupAccess(r))
	if err != nil {
		return err
	}
	wctx, err := a.ceremonyContext(r)
	if err != nil {
		return err
	}
	payload := webauthn.RegistrationPayload{Username: &plan.Username, FirstAdmin: &plan.FirstAdmin}
	if plan.InviteID != "" {
		payload.LinkID = &plan.InviteID
	}
	// The account does not exist yet; its WebAuthn user handle is a fresh
	// random id.
	user := webauthn.User{ID: httpx.NewUUID(), Username: plan.Username}
	out, err := a.beginRegistration(ctx, wctx, user, nil, plan.Username, "", payload)
	if err != nil {
		return err
	}
	return httpx.OK(w, out)
}

func (a *API) finishPasskeySignUp(w http.ResponseWriter, r *http.Request) error {
	challengeID, resp, err := decodeRegistrationVerify(r)
	if err != nil {
		return err
	}
	ctx := r.Context()
	credential, payload, err := a.finishRegistration(ctx, challengeID, resp)
	if err != nil {
		return err
	}
	// Only a sign-up challenge carries a username; enroll, recovery and
	// adding a passkey carry a user id.
	if !present(payload.Username) || payload.FirstAdmin == nil || payload.UserID != nil || payload.RecoveryHash != nil {
		return httpx.BadRequest(msgInvalidSignUp).WithCode(codeInvalidRegistration)
	}
	firstAdmin := *payload.FirstAdmin
	if firstAdmin && !a.hasSetupAccess(r) {
		return httpx.NewError(http.StatusForbidden, "forbidden", identity.SetupAccessRequired)
	}
	user, err := a.identity.CreatePasskeyAccount(ctx, identity.SignUpPlan{
		Username:   *payload.Username,
		FirstAdmin: firstAdmin,
		InviteID:   value(payload.LinkID),
	}, credential)
	if err != nil {
		return err
	}
	if firstAdmin {
		http.SetCookie(w, identity.ClearSetupAccessCookie(a.secureCookies()))
	}
	token, data, err := a.sessions.Create(ctx, r, user.ID)
	if err != nil {
		return err
	}
	a.cookies.ClearAccountReactivation(w)
	a.cookies.SetSession(w, token)
	session, err := a.identity.Session(ctx, data)
	if err != nil {
		return err
	}
	return httpx.OK(w, session)
}

// Sign-in.

func (a *API) startPasskeySignIn(w http.ResponseWriter, r *http.Request) error {
	if !a.settings.PasskeyEnabled() {
		return identity.PasskeysDisabled(identity.PasskeySignInDisabled)
	}
	wctx, err := a.ceremonyContext(r)
	if err != nil {
		return err
	}
	opts := webauthn.NewAuthenticationOptions(wctx)
	id, err := a.challenges.Insert(r.Context(), a.pool, webauthn.NewChallengeRow{
		Purpose:    webauthn.PurposeAuthentication,
		Identifier: webauthn.DiscoverableIdentifier,
		Challenge:  opts.Challenge,
		Payload:    wctx,
		TTL:        webauthn.AuthenticationTTL,
	})
	if err != nil {
		return err
	}
	return httpx.OK(w, authenticationOptions{ChallengeID: id, Options: opts})
}

func (a *API) finishPasskeySignIn(w http.ResponseWriter, r *http.Request) error {
	var body authenticationVerifyRequest
	if err := httpx.DecodeJSON(r, &body); err != nil {
		return err
	}
	v := httpx.NewValidator("request body")
	challengeID := validateChallengeID(v, body.ChallengeID)
	body.Response.Validate(v, "response")
	if err := v.Err(); err != nil {
		return err
	}
	if !a.settings.PasskeyEnabled() {
		return identity.PasskeysDisabled(identity.PasskeySignInDisabled)
	}
	ctx := r.Context()
	ch, err := a.challenges.Consume(ctx, a.pool, webauthn.ChallengeMatch{
		Purpose: webauthn.PurposeAuthentication, ID: challengeID,
	})
	if errors.Is(err, webauthn.ErrChallengeExpired) {
		return httpx.BadRequest(msgSignInExpired).WithCode(codeChallengeExpired)
	}
	if err != nil {
		return err
	}
	wctx, err := webauthn.ParseContext(ch.Payload)
	if err != nil {
		return httpx.BadRequest(msgChallengePayload)
	}
	// The assertion names its credential by `id`, which the verifier
	// requires to equal rawId; registration stored the same base64url of the
	// authenticator's credential id.
	stored, err := a.identity.FindPasskeyByCredentialID(ctx, body.Response.ID)
	if err != nil {
		return err
	}
	if stored == nil {
		return httpx.BadRequest(msgPasskeyNotRegistered)
	}
	verified, err := webauthn.VerifyAuthentication(&body.Response, ch.Challenge, wctx, webauthn.Credential{
		ID:        stored.CredentialID,
		PublicKey: base64.RawURLEncoding.EncodeToString(stored.PublicKey),
		Counter:   stored.Counter,
	})
	if err != nil {
		return verificationFailed(err)
	}
	if err := a.identity.RecordPasskeyUse(ctx, stored.ID, int64(verified.NewCounter)); err != nil {
		return err
	}
	signIn, err := a.identity.CompleteSignIn(ctx, r, stored.UserID)
	if err != nil {
		return err
	}
	return a.respondSignIn(w, r, signIn)
}

// Passkey links.

type passkeyLinkTokenRequest struct {
	Token *string `json:"token"`
}

func decodeLinkToken(r *http.Request) (string, error) {
	var body passkeyLinkTokenRequest
	if err := httpx.DecodeJSON(r, &body); err != nil {
		return "", err
	}
	v := httpx.NewValidator("request body")
	token := requiredTrimmed(v, "token", body.Token)
	return token, v.Err()
}

func (a *API) resolvePasskeyLink(w http.ResponseWriter, r *http.Request) error {
	token, err := decodeLinkToken(r)
	if err != nil {
		return err
	}
	target, err := a.identity.ResolvePasskeyLink(r.Context(), token)
	if err != nil {
		return err
	}
	return httpx.OK(w, target)
}

func (a *API) startPasskeyEnroll(w http.ResponseWriter, r *http.Request) error {
	token, err := decodeLinkToken(r)
	if err != nil {
		return err
	}
	ctx := r.Context()
	link, err := a.identity.EnrollLink(ctx, token)
	if err != nil {
		return err
	}
	user := link.User
	existing, err := a.identity.PasskeyCredentials(ctx, user.ID)
	if err != nil {
		return err
	}
	wctx, err := a.ceremonyContext(r)
	if err != nil {
		return err
	}
	payload := webauthn.RegistrationPayload{UserID: &user.ID, LinkID: &link.ID}
	out, err := a.beginRegistration(ctx, wctx, webauthn.User{ID: user.ID, Username: user.Username},
		existing, user.ID, user.ID, payload)
	if err != nil {
		return err
	}
	return httpx.OK(w, out)
}

func (a *API) finishPasskeyEnroll(w http.ResponseWriter, r *http.Request) error {
	challengeID, resp, err := decodeRegistrationVerify(r)
	if err != nil {
		return err
	}
	ctx := r.Context()
	credential, payload, err := a.finishRegistration(ctx, challengeID, resp)
	if err != nil {
		return err
	}
	if !present(payload.UserID) || !present(payload.LinkID) || present(payload.RecoveryHash) {
		return httpx.BadRequest(msgInvalidRegistration).WithCode(codeInvalidRegistration)
	}
	signIn, err := a.identity.EnrollPasskey(ctx, r, *payload.UserID, *payload.LinkID, credential)
	if err != nil {
		return err
	}
	return a.respondSignIn(w, r, signIn)
}

// Recovery.

type startAccountRecoveryRequest struct {
	Username    *string `json:"username"`
	RecoveryKey *string `json:"recoveryKey"`
}

func (a *API) startAccountRecovery(w http.ResponseWriter, r *http.Request) error {
	var body startAccountRecoveryRequest
	if err := httpx.DecodeJSON(r, &body); err != nil {
		return err
	}
	v := httpx.NewValidator("request body")
	v.Check(body.Username != nil, "username", "Required")
	v.Check(body.RecoveryKey != nil, "recoveryKey", "Required")
	if err := v.Err(); err != nil {
		return err
	}
	username := strings.TrimSpace(*body.Username)
	// Five tries per username from one address, on top of the per-address
	// limit, so guessing one account's key is slow even from few addresses.
	if ok, retry := a.recoveryPerName.Allow(a.sessions.ClientIP(r) + "\x00" + strings.ToLower(username)); !ok {
		return httpx.TooManyRequests(retry)
	}
	ctx := r.Context()
	target, err := a.identity.StartRecovery(ctx, username, *body.RecoveryKey)
	if err != nil {
		return err
	}
	user := &target.User
	existing, err := a.identity.PasskeyCredentials(ctx, user.ID)
	if err != nil {
		return err
	}
	wctx, err := a.ceremonyContext(r)
	if err != nil {
		return err
	}
	payload := webauthn.RegistrationPayload{UserID: &user.ID, RecoveryHash: &target.RecoveryHash}
	out, err := a.beginRegistration(ctx, wctx, webauthn.User{ID: user.ID, Username: user.Username},
		existing, user.ID, user.ID, payload)
	if err != nil {
		return err
	}
	return httpx.OK(w, out)
}

func (a *API) finishAccountRecovery(w http.ResponseWriter, r *http.Request) error {
	challengeID, resp, err := decodeRegistrationVerify(r)
	if err != nil {
		return err
	}
	ctx := r.Context()
	credential, payload, err := a.finishRegistration(ctx, challengeID, resp)
	if err != nil {
		return err
	}
	if !present(payload.UserID) || !present(payload.RecoveryHash) || present(payload.LinkID) || present(payload.Username) {
		return httpx.BadRequest(msgInvalidRegistration).WithCode(codeInvalidRegistration)
	}
	signIn, key, err := a.identity.FinishRecovery(ctx, r, *payload.UserID, *payload.RecoveryHash, credential)
	if err != nil {
		return err
	}
	if err := signIn.Apply(w, a.cookies); err != nil {
		return err
	}
	session, err := a.identity.Session(ctx, signIn.Session)
	if err != nil {
		return err
	}
	return httpx.OK(w, identity.AccountRecovery{Session: session, RecoveryKey: *key})
}
