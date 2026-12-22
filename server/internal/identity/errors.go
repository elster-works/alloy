package identity

import (
	"net/http"

	"github.com/elster-works/funkbild/server/internal/httpx"
)

// API errors this package returns. Each is a fresh value, so a caller may
// decorate it without affecting others.

// AccountBanned is the 403 for an account an administrator suspended.
func AccountBanned() *httpx.Error {
	return httpx.NewError(http.StatusForbidden, "account_banned",
		"This account has been banned by an administrator.")
}

// AccountReactivationRequired is the 409 for a sign-in to an account its
// owner disabled; the reactivation cookie travels with it.
func AccountReactivationRequired() *httpx.Error {
	return httpx.NewError(http.StatusConflict, "account_reactivation_required",
		"Reactivate your account to finish signing in.")
}

// PasskeysDisabled is the 400 while passkeys are off. message differs by
// flow: "Passkey sign-in is currently disabled." or "Passkey sign-up is
// currently disabled.".
func PasskeysDisabled(message string) *httpx.Error {
	return httpx.BadRequest(message).WithCode("passkeys_disabled")
}

// Messages for PasskeysDisabled.
const (
	PasskeySignInDisabled = "Passkey sign-in is currently disabled."
	PasskeySignUpDisabled = "Passkey sign-up is currently disabled."
)

// OAuthDisabled is the 400 while the OIDC provider is off or has no client
// secret.
func OAuthDisabled() *httpx.Error {
	return httpx.BadRequest("OAuth provider is not enabled.").WithCode("oauth_disabled")
}

// LastAdminSignIn is the 400 for a change that would leave no active admin
// with a usable sign-in method.
func LastAdminSignIn() *httpx.Error {
	return httpx.BadRequest("Cannot remove the last admin with a sign-in method. " +
		"Add a sign-in method to another admin first.").WithCode("last_admin_sign_in")
}

func lastSignInMethod(message string) *httpx.Error {
	return httpx.BadRequest(message).WithCode("last_sign_in_method")
}

func invalidUsername(message string) *httpx.Error {
	return httpx.BadRequest(message).WithCode("invalid_username")
}

func invalidDisplayName(message string) *httpx.Error {
	return httpx.BadRequest(message).WithCode("invalid_display_name")
}

// UsernameTaken is the 409 for a username another account holds (compared
// case-insensitively).
func UsernameTaken() *httpx.Error {
	return httpx.Conflict("Username is already taken.").WithCode("username_taken")
}

func usernameManaged() *httpx.Error {
	return httpx.BadRequest("Your username is managed by your sign-in provider.").WithCode("username_managed")
}

// Plain messages (code bad_request unless noted).
const (
	// PasskeyLinkInvalid: 404 when a link is resolved, 400 when it is used.
	PasskeyLinkInvalid  = "This link has expired or was already used."
	recoveryKeyMismatch = "That username and recovery key do not match."
	setupAlreadyDone    = "Setup is already complete."
	// SetupAccessRequired is the 403 message without setup access.
	SetupAccessRequired     = "Enter the setup token first."
	setupAdminClaimRequired = "Only an account your sign-in provider marks as an admin can finish setup."
	reactivationExpired     = "Account reactivation expired."
	oauthExpired            = "OAuth sign-in expired. Try again."
	oauthLinkedElsewhere    = "OAuth account is already linked to another user."
	oauthNoLinkedAccount    = "No Funkbild account is linked to this OAuth account. " +
		"Sign in with another method and link it from settings."
	// OAuthGenericFailure is what a client sees for a failure whose detail
	// may quote secrets, such as a failed account write.
	OAuthGenericFailure = "OAuth sign-in failed."
)
