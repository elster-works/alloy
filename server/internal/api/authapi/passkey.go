package authapi

import (
	"errors"
	"net/http"
	"strings"

	"github.com/elster-works/funkbild/server/internal/api/passkeys"
	"github.com/elster-works/funkbild/server/internal/httpx"
	"github.com/elster-works/funkbild/server/internal/identity"
	"github.com/elster-works/funkbild/server/internal/webauthn"
)

// Messages of the passkey flows.
const (
	msgSignInExpired        = "Passkey sign-in expired. Try again."
	msgChallengePayload     = "Passkey challenge payload is invalid."
	msgPasskeyNotRegistered = "Passkey is not registered."
	msgInvalidSignUp        = "Invalid registration request."
	msgInvalidRegistration  = "Invalid passkey registration request."
	codeChallengeExpired    = "passkey_challenge_expired"
	codeInvalidRegistration = "invalid_passkey_registration"
)

// authenticationOptions is the WebAuthnAuthenticationOptions schema.
type authenticationOptions struct {
	ChallengeID string                          `json:"challengeId"`
	Options     *webauthn.AuthenticationOptions `json:"options"`
}

// Registration and sign-in use the same challenge envelope.
type verifyRequest[T any] struct {
	ChallengeID *string `json:"challengeId"`
	Response    T       `json:"response"`
}

func validateChallengeID(v *httpx.Validator, id *string) string {
	if id == nil {
		v.Add("challengeId", "Required")
		return ""
	}
	v.Check(httpx.IsUUID(*id), "challengeId", "Invalid uuid")
	return *id
}

// ceremonyContext picks the origin and RP ID for a new ceremony from the
// request's Origin header.
func (a *API) ceremonyContext(r *http.Request) (webauthn.Context, error) {
	return webauthn.ChallengeContext(a.PublicServerURL, r.Header.Get("Origin"), a.TrustedOrigins)
}

func (a *API) beginRegistration(w http.ResponseWriter, r *http.Request, user webauthn.User, payload webauthn.RegistrationPayload) error {
	var existing []webauthn.ExistingCredential
	var err error
	if payload.UserID != nil {
		existing, err = a.Identity.PasskeyCredentials(r.Context(), user.ID)
		if err != nil {
			return err
		}
	}
	payload.Context, err = a.ceremonyContext(r)
	if err != nil {
		return err
	}
	opts, err := webauthn.NewRegistrationOptions(payload.Context, user, existing)
	if err != nil {
		return err
	}
	out, err := passkeys.Start(r.Context(), a.Pool, a.Challenges, opts, payload)
	return httpx.OKResult(w, out, err)
}

func (a *API) finishRegistration(r *http.Request) (webauthn.Registration, webauthn.RegistrationPayload, error) {
	var body verifyRequest[webauthn.RegistrationResponse]
	if err := httpx.DecodeJSON(r, &body); err != nil {
		return webauthn.Registration{}, webauthn.RegistrationPayload{}, err
	}
	v := httpx.NewValidator("request body")
	id := validateChallengeID(v, body.ChallengeID)
	body.Response.Validate(v, "response")
	if err := v.Err(); err != nil {
		return webauthn.Registration{}, webauthn.RegistrationPayload{}, err
	}
	return passkeys.Finish(r.Context(), a.Pool, a.Challenges, id, &body.Response)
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
	return a.Identity.HasSetupAccess(readCookie(r, identity.SetupAccessCookie))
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
	plan, err := a.Identity.PrepareSignUp(ctx, username, invite, a.hasSetupAccess(r))
	if err != nil {
		return err
	}
	payload := webauthn.RegistrationPayload{AccountID: &plan.UserID, Username: &plan.Username, FirstAdmin: &plan.FirstAdmin}
	if plan.InviteID != "" {
		payload.LinkID = &plan.InviteID
	}
	user := webauthn.User{ID: plan.UserID, Username: plan.Username}
	return a.beginRegistration(w, r, user, payload)
}

func (a *API) finishPasskeySignUp(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	credential, payload, err := a.finishRegistration(r)
	if err != nil {
		return err
	}
	// Only a sign-up challenge carries a username and a new account's id;
	// enroll, recovery and adding a passkey carry a user id.
	if !present(payload.Username) || !httpx.IsUUID(value(payload.AccountID)) || payload.FirstAdmin == nil || payload.UserID != nil || payload.RecoveryHash != nil {
		return httpx.BadRequest(msgInvalidSignUp).WithCode(codeInvalidRegistration)
	}
	firstAdmin := *payload.FirstAdmin
	if firstAdmin && !a.hasSetupAccess(r) {
		return httpx.NewError(http.StatusForbidden, "forbidden", identity.SetupAccessRequired)
	}
	user, err := a.Identity.CreatePasskeyAccount(ctx, identity.SignUpPlan{
		UserID:     *payload.AccountID,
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
	token, data, err := a.Sessions.Create(ctx, r, user.ID)
	if err != nil {
		return err
	}
	a.cookies.ClearAccountReactivation(w)
	a.cookies.SetSession(w, token)
	session, err := a.Identity.Session(ctx, data)
	return httpx.OKResult(w, session, err)
}

// Sign-in.

func (a *API) startPasskeySignIn(w http.ResponseWriter, r *http.Request) error {
	if !a.Settings.PasskeyEnabled() {
		return identity.PasskeysDisabled(identity.PasskeySignInDisabled)
	}
	wctx, err := a.ceremonyContext(r)
	if err != nil {
		return err
	}
	opts := webauthn.NewAuthenticationOptions(wctx)
	id, err := a.Challenges.Insert(r.Context(), a.Pool, webauthn.NewChallengeRow{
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
	var body verifyRequest[webauthn.AuthenticationResponse]
	if err := httpx.DecodeJSON(r, &body); err != nil {
		return err
	}
	v := httpx.NewValidator("request body")
	challengeID := validateChallengeID(v, body.ChallengeID)
	body.Response.Validate(v, "response")
	if err := v.Err(); err != nil {
		return err
	}
	if !a.Settings.PasskeyEnabled() {
		return identity.PasskeysDisabled(identity.PasskeySignInDisabled)
	}
	ctx := r.Context()
	ch, err := a.Challenges.Consume(ctx, a.Pool, webauthn.ChallengeMatch{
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
	stored, err := a.Identity.FindPasskey(ctx, body.Response.ID, body.Response.UserHandle)
	if err != nil {
		return err
	}
	if stored == nil {
		return httpx.BadRequest(msgPasskeyNotRegistered)
	}
	verified, err := webauthn.VerifyAuthentication(&body.Response, ch.Challenge, wctx, stored.Credential)
	if err != nil {
		return passkeys.VerificationFailed(err)
	}
	recorded, err := a.Identity.RecordPasskeyUse(ctx, stored.ID, body.Response.UserHandle, int64(verified.NewCounter))
	if err != nil {
		return err
	}
	if !recorded {
		return httpx.BadRequest(msgPasskeyNotRegistered)
	}
	signIn, err := a.Identity.CompleteSignIn(ctx, r, stored.UserID)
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
	target, err := a.Identity.ResolvePasskeyLink(r.Context(), token)
	return httpx.OKResult(w, target, err)
}

func (a *API) startPasskeyEnroll(w http.ResponseWriter, r *http.Request) error {
	token, err := decodeLinkToken(r)
	if err != nil {
		return err
	}
	ctx := r.Context()
	link, err := a.Identity.EnrollLink(ctx, token)
	if err != nil {
		return err
	}
	user := link.User
	payload := webauthn.RegistrationPayload{UserID: &user.ID, LinkID: &link.ID}
	return a.beginRegistration(w, r, webauthn.User{ID: user.ID, Username: user.Username}, payload)
}

func (a *API) finishPasskeyEnroll(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	credential, payload, err := a.finishRegistration(r)
	if err != nil {
		return err
	}
	if !present(payload.UserID) || !present(payload.LinkID) || present(payload.RecoveryHash) {
		return httpx.BadRequest(msgInvalidRegistration).WithCode(codeInvalidRegistration)
	}
	signIn, err := a.Identity.EnrollPasskey(ctx, r, *payload.UserID, *payload.LinkID, credential)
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
	if ok, retry := a.recoveryPerName.Allow(a.Sessions.ClientIP(r) + "\x00" + strings.ToLower(username)); !ok {
		return httpx.TooManyRequests(retry)
	}
	ctx := r.Context()
	target, err := a.Identity.StartRecovery(ctx, username, *body.RecoveryKey)
	if err != nil {
		return err
	}
	user := &target.User
	payload := webauthn.RegistrationPayload{UserID: &user.ID, RecoveryHash: &target.RecoveryHash}
	return a.beginRegistration(w, r, webauthn.User{ID: user.ID, Username: user.Username}, payload)
}

func (a *API) finishAccountRecovery(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	credential, payload, err := a.finishRegistration(r)
	if err != nil {
		return err
	}
	if !present(payload.UserID) || !present(payload.RecoveryHash) || present(payload.LinkID) || present(payload.Username) {
		return httpx.BadRequest(msgInvalidRegistration).WithCode(codeInvalidRegistration)
	}
	signIn, key, err := a.Identity.FinishRecovery(ctx, r, *payload.UserID, *payload.RecoveryHash, credential)
	if err != nil {
		return err
	}
	if err := signIn.Apply(w, a.cookies); err != nil {
		return err
	}
	session, err := a.Identity.Session(ctx, signIn.Session)
	if err != nil {
		return err
	}
	return httpx.OK(w, identity.AccountRecovery{Session: session, RecoveryKey: *key})
}
