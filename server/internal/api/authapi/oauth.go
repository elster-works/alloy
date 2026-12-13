package authapi

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/zekurio/alloy/server/internal/auth"
	"github.com/zekurio/alloy/server/internal/httpx"
	"github.com/zekurio/alloy/server/internal/identity"
	"github.com/zekurio/alloy/server/internal/oidc"
	"github.com/zekurio/alloy/server/internal/webauthn"
)

const msgSignInAgainToLink = "Sign in again before linking this account."

// oidcClient builds the provider client from the current config. The cache
// keeps discovery between requests for as long as the provider settings
// stay the same.
func (a *API) oidcClient() *oidc.Client {
	c := a.settings.OIDC()
	return a.oidcCache.Client(oidc.Settings{
		ClientID:         c.ClientID,
		ClientSecret:     a.settings.OIDCClientSecret(),
		IssuerURL:        c.IssuerURL,
		AuthorizationURL: c.AuthorizationURL,
		TokenURL:         c.TokenURL,
		UserInfoURL:      c.UserInfoURL,
		Scopes:           c.Scopes,
		PKCE:             c.PKCE,
		TokenAuthMethod:  oidc.TokenAuthMethod(c.TokenAuthMethod),
		FetchUserInfo:    c.FetchUserInfo,
		AuthParams:       c.AuthParams,
		UIDClaim:         c.UIDClaim,
		UsernameClaim:    c.UsernameClaim,
		AvatarClaim:      c.AvatarClaim,
		QuotaClaim:       c.QuotaClaim,
		RoleClaim:        c.RoleClaim,
		RedirectURI:      oidc.CallbackURL(a.publicServerURL),
	}, a.httpClient)
}

// startOAuthRequest is StartOAuthSignInRequest and LinkMyAccountRequest.
type startOAuthRequest struct {
	CallbackURL *string `json:"callbackURL"`
}

func (a *API) startOAuthSignIn(w http.ResponseWriter, r *http.Request) error {
	return a.startOAuth(w, r, oidc.ModeSignIn, "", "Could not start OAuth sign-in.")
}

func (a *API) linkMyAccount(w http.ResponseWriter, r *http.Request) error {
	return a.startOAuth(w, r, oidc.ModeLink, auth.ViewerID(r.Context()), "Could not start OAuth link.")
}

// startOAuth builds the authorization URL and stores the state challenge.
// The state cookie carries a browser nonce stored with the state, so the
// callback only accepts a state from the browser that started it. The OIDC
// nonce binds the ID token to this authorization request.
func (a *API) startOAuth(w http.ResponseWriter, r *http.Request, mode oidc.Mode, userID, fallback string) error {
	var body startOAuthRequest
	if err := httpx.DecodeJSON(r, &body); err != nil {
		return err
	}
	if !a.settings.OIDCUsable() {
		return identity.OAuthDisabled()
	}
	requested := ""
	if body.CallbackURL != nil {
		requested = strings.TrimSpace(*body.CallbackURL)
	}
	callbackURL, err := oidc.NormalizeCallbackURL(requested, a.publicServerURL, a.trustedOrigins)
	if err != nil {
		return httpx.BadRequest(oidc.PublicMessage(err)).WithCode("untrusted_callback_url")
	}
	client := a.oidcClient()
	payload := oidc.ChallengePayload{
		BrowserNonce: oidc.RandomValue(),
		CallbackURL:  callbackURL,
		Mode:         mode,
		UserID:       userID,
		Nonce:        oidc.RandomValue(),
	}
	if client.Settings().PKCE {
		payload.CodeVerifier = oidc.RandomValue()
	}
	state := oidc.RandomValue()
	ctx := r.Context()
	authURL, err := client.AuthorizationURL(ctx, oidc.AuthRequest{
		State: state, CodeVerifier: payload.CodeVerifier, Nonce: payload.Nonce,
	})
	if err != nil {
		if errors.Is(err, context.Canceled) {
			return err
		}
		a.log.Warn("OIDC authorization request failed", "err", err)
		message := fallback
		var oe *oidc.Error
		if errors.As(err, &oe) && oe.Message != "" {
			message = oe.Message
		}
		return httpx.BadRequest(message).WithCause(err)
	}
	_, err = a.challenges.Insert(ctx, a.pool, webauthn.NewChallengeRow{
		Purpose:    oidc.ChallengePurpose,
		Identifier: state,
		Challenge:  state,
		Payload:    payload,
		// A link belongs to the account that started it, so deleting the
		// account removes it.
		UserID: userID,
		TTL:    oidc.StateTTL,
	})
	if err != nil {
		return err
	}
	a.cookies.SetOAuthState(w, payload.BrowserNonce)
	return httpx.OK(w, redirectURL{URL: authURL})
}

func (a *API) handleOAuthCallback(w http.ResponseWriter, r *http.Request) error {
	if r.PathValue("provider") != oidc.ProviderID {
		return httpx.NotFound()
	}
	// A bare 302: the spec declares no body, and every target is absolute.
	redirect := func(to string) error {
		w.Header().Set("Location", to)
		w.WriteHeader(http.StatusFound)
		return nil
	}
	fail := func(err error) error {
		a.log.Warn("OIDC callback refused", "err", err)
		return redirect(oidc.FallbackErrorRedirect(a.publicServerURL, callbackErrorMessage(err)))
	}

	// The state cookie is single-use: clear it before anything can fail,
	// including a provider that was turned off mid-flow.
	browserNonce := a.cookies.OAuthState(r)
	a.cookies.ClearOAuthState(w)
	if !a.settings.OIDCUsable() {
		return fail(identity.OAuthDisabled())
	}
	query := r.URL.Query()
	state := query.Get("state")
	if state == "" {
		return fail(oidc.ErrStateMissing)
	}
	ctx := r.Context()
	ch, err := a.challenges.Consume(ctx, a.pool, webauthn.ChallengeMatch{
		Purpose: oidc.ChallengePurpose, Identifier: state, Challenge: state,
	})
	if errors.Is(err, webauthn.ErrChallengeExpired) {
		return fail(oidc.ErrStateExpired)
	}
	if err != nil {
		return fail(err)
	}
	payload, err := oidc.ParseChallengePayload(ch.Payload)
	if err != nil {
		return fail(err)
	}

	to, err := a.finishOAuthCallback(w, r, state, browserNonce, payload)
	if err == nil {
		return redirect(to)
	}
	if errors.Is(err, context.Canceled) {
		return err
	}
	a.log.Warn("OIDC "+string(payload.Mode)+" callback failed", "err", err)
	message := callbackErrorMessage(err)
	// A failed link keeps the user signed in, so it goes back to where it
	// started (settings). A failed sign-in leaves them signed out, so it goes
	// to /login, where the error can show; during setup /login redirects to
	// /setup, so those go back to where the sign-in started too.
	if payload.Mode == oidc.ModeLink || a.identity.SetupRequired() {
		return redirect(oidc.CallbackURLWithError(payload.CallbackURL, message))
	}
	return redirect(oidc.LoginURLWithError(payload.CallbackURL, message))
}

func (a *API) finishOAuthCallback(w http.ResponseWriter, r *http.Request, state, browserNonce string, payload oidc.ChallengePayload) (string, error) {
	if !oidc.BrowserNonceMatches(browserNonce, payload.BrowserNonce) {
		return "", oidc.ErrBrowserMismatch
	}
	ctx := r.Context()
	profile, err := a.oidcClient().Exchange(ctx, oidc.Callback{
		Query:        r.URL.Query(),
		State:        state,
		CodeVerifier: payload.CodeVerifier,
		Nonce:        payload.Nonce,
	})
	if err != nil {
		return "", err
	}
	identityProfile := profileOf(profile)
	callbackURL := payload.CallbackURL

	if payload.Mode == oidc.ModeLink {
		data, err := a.sessions.Get(r)
		if err != nil {
			return "", err
		}
		if data == nil || !data.User.Active() || data.User.ID != payload.UserID {
			return "", httpx.BadRequest(msgSignInAgainToLink)
		}
		if err := a.identity.LinkOAuthAccount(ctx, data.User.ID, identityProfile); err != nil {
			return "", err
		}
		a.log.Info("linked OIDC account", "user", data.User.ID)
		return callbackURL, nil
	}

	result, err := a.identity.OAuthSignIn(ctx, r, callbackURL, identityProfile)
	if err != nil {
		return "", err
	}
	switch result.Kind {
	case identity.OAuthLinkRequired:
		a.cookies.SetOAuthPendingLink(w, result.PendingToken)
		return oidc.LoginURLWithLink(callbackURL), nil
	case identity.OAuthFirstAdmin:
		// The first admin cannot be disabled; whatever the result, it goes
		// back to where setup started.
		_ = result.SignIn.Apply(w, a.cookies)
		return callbackURL, nil
	}
	switch result.SignIn.Kind {
	case identity.SignInNeedsReactivation:
		_ = result.SignIn.Apply(w, a.cookies)
		return oidc.LoginURLWithAccountReactivation(callbackURL), nil
	case identity.SignInRefusedBanned:
		banned := result.SignIn.Apply(w, a.cookies)
		return oidc.LoginURLWithError(callbackURL, callbackErrorMessage(banned)), nil
	}
	if err := result.SignIn.Apply(w, a.cookies); err != nil {
		return "", err
	}
	if result.Kind == identity.OAuthCreated {
		return oidc.CallbackURLWithWelcome(callbackURL), nil
	}
	return callbackURL, nil
}

// callbackErrorMessage is what the oauth_error parameter may say: Alloy's
// own API error messages, the oidc package's safe messages, and otherwise
// the generic one, since other errors can quote provider tokens or SQL.
func callbackErrorMessage(err error) string {
	if apiErr, ok := httpx.AsError(err); ok && apiErr.Status < 500 {
		return apiErr.Message
	}
	return oidc.PublicMessage(err)
}

// profileOf converts the provider profile into identity's stored form.
func profileOf(p *oidc.Profile) identity.OAuthProfile {
	out := identity.OAuthProfile{ProviderAccountID: p.ProviderAccountID, StorageQuotaBytes: p.StorageQuotaBytes}
	if p.UsernameHint != "" {
		hint := p.UsernameHint
		out.UsernameHint = &hint
	}
	if p.AvatarURL != "" {
		avatar := p.AvatarURL
		out.AvatarURL = &avatar
	}
	if p.Role != "" {
		role := string(p.Role)
		out.Role = &role
	}
	return out
}

// Pending links.

func (a *API) getPendingOAuthLink(w http.ResponseWriter, r *http.Request) error {
	token := a.cookies.OAuthPendingLink(r)
	pending, err := a.identity.PendingOAuthLink(r.Context(), token)
	if err != nil {
		return err
	}
	if token != "" && pending == nil {
		a.cookies.ClearOAuthPendingLink(w)
	}
	return httpx.OK(w, pending)
}

func (a *API) discardPendingOAuthLink(w http.ResponseWriter, r *http.Request) error {
	token := a.cookies.OAuthPendingLink(r)
	a.cookies.ClearOAuthPendingLink(w)
	if err := a.identity.DiscardPendingOAuthLink(r.Context(), token); err != nil {
		return err
	}
	return httpx.NoContent(w)
}

func (a *API) linkPendingOAuth(w http.ResponseWriter, r *http.Request) error {
	token := a.cookies.OAuthPendingLink(r)
	// Cleared before the attempt, so a failure also ends the pending link.
	a.cookies.ClearOAuthPendingLink(w)
	to, err := a.identity.LinkPendingOAuth(r.Context(), token, auth.ViewerID(r.Context()))
	if err != nil {
		return err
	}
	return httpx.OK(w, redirectURL{URL: to})
}

func (a *API) signUpPendingOAuth(w http.ResponseWriter, r *http.Request) error {
	// A signed-in browser links the pending identity instead. A stale tab
	// must not swap it into a new account, so refuse before using the record
	// up.
	data, err := a.sessions.Get(r)
	if err != nil {
		return err
	}
	if data != nil {
		return httpx.BadRequest("Sign out before creating a new account.")
	}
	token := a.cookies.OAuthPendingLink(r)
	a.cookies.ClearOAuthPendingLink(w)
	signIn, callbackURL, err := a.identity.SignUpPendingOAuth(r.Context(), r, token)
	if err != nil {
		return err
	}
	if err := signIn.Apply(w, a.cookies); err != nil {
		return err
	}
	return httpx.OK(w, redirectURL{URL: oidc.CallbackURLWithWelcome(callbackURL)})
}
