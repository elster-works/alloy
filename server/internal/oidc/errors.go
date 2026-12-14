package oidc

import (
	"cmp"
	"context"
	"errors"
	"fmt"
)

// Stage says which step of the flow failed.
type Stage string

const (
	// StageConfig: the settings are incomplete or invalid.
	StageConfig Stage = "config"
	// StageDiscovery: the provider metadata could not be loaded or is
	// invalid, or a discovered endpoint is unusable.
	StageDiscovery Stage = "discovery"
	// StageAuthorization: the provider sent the browser back with an
	// error= parameter (the user denied access, the request was invalid).
	StageAuthorization Stage = "authorization"
	// StageCallback: the callback parameters are invalid (state, iss, code).
	StageCallback Stage = "callback"
	// StageToken: the token request failed or its response is invalid.
	StageToken Stage = "token"
	// StageIDToken: the ID token failed validation.
	StageIDToken Stage = "id_token"
	// StageUserInfo: the userinfo request failed or its response is invalid.
	StageUserInfo Stage = "userinfo"
	// StageProfile: the claims do not identify the user.
	StageProfile Stage = "profile"
)

func (s Stage) String() string { return cmp.Or(string(s), "unknown") }

// GenericMessage is what the browser sees for a failure whose detail is not
// safe to show.
const GenericMessage = "OAuth sign-in failed."

// Messages shown in the oauth_error parameter. Most are openid-client's
// fixed messages, kept verbatim because the web app matches on them.
const (
	msgEndpointsIncomplete = "OAuth provider endpoints are incomplete."
	msgMalformedToken      = "OAuth provider returned a malformed access token."
	msgMissingSubject      = "OAuth profile is missing a subject."
	msgIssuerMismatch      = "discovered metadata issuer does not match the expected issuer"
	msgHTTPSOnly           = "only requests to HTTPS are allowed"
	msgHTTPOnly            = "only requests to HTTP or HTTPS are allowed"
	msgStatus              = "unexpected HTTP response status code"
	msgContentType         = "unexpected response content-type"
	msgParse               = "parsing error occured" // sic, openid-client's spelling
	msgInvalid             = "invalid response encountered"
	msgClaim               = "unexpected JWT claim value encountered"
	msgAttribute           = "unexpected JSON attribute value encountered"
	msgTimestamp           = "JWT timestamp claim value failed validation"
	msgUnsupported         = "unsupported operation"
	msgTimeout             = "operation timed out"
	msgAborted             = "operation aborted"
	msgNoKeys              = "error when selecting a JWT verification key, no applicable keys found"
	msgManyKeys            = `error when selecting a JWT verification key, multiple applicable keys found, a "kid" JWT Header Parameter is required`
	msgNoAlgConfig         = `missing client or server configuration to verify used JWT "alg" header parameter`
	msgTooLarge            = "OAuth provider response is too large."
)

// Error is a failed OIDC step. Message is safe to put in the oauth_error
// redirect parameter or an API error body; Error() adds the cause for logs
// and may quote provider responses, so never show it to a browser.
type Error struct {
	Stage   Stage
	Message string
	Err     error
}

func (e *Error) Error() string {
	msg := "oidc " + e.Stage.String() + ": " + e.Message
	if e.Err != nil {
		msg += ": " + e.Err.Error()
	}
	return msg
}

func (e *Error) Unwrap() error { return e.Err }

// Timeout reports whether a provider request ran out of time.
func (e *Error) Timeout() bool { return errors.Is(e.Err, context.DeadlineExceeded) }

// PublicMessage is the message for the oauth_error redirect parameter: the
// Error's Message, or GenericMessage for anything else. Callers check their
// own error types (session, account linking, setup) before falling back to
// this.
func PublicMessage(err error) string {
	var e *Error
	if errors.As(err, &e) && e.Message != "" {
		return e.Message
	}
	return GenericMessage
}

func fail(stage Stage, msg string, cause error) *Error {
	return &Error{Stage: stage, Message: msg, Err: cause}
}

func failf(stage Stage, msg string, format string, args ...any) *Error {
	return &Error{Stage: stage, Message: msg, Err: fmt.Errorf(format, args...)}
}

// providerMessage formats an OAuth error the provider returned.
func providerMessage(prefix, code, description string, status int) string {
	detail := code
	if description != "" {
		detail = code + ": " + description
	}
	if status != 0 {
		return fmt.Sprintf("%s (%d): %s", prefix, status, detail)
	}
	return prefix + ": " + detail
}

// requestFailure classifies a transport error. Timeouts and cancellations
// get openid-client's messages; other network errors get the generic one.
func requestFailure(stage Stage, parent context.Context, err error) *Error {
	switch {
	case parent.Err() != nil:
		return fail(stage, msgAborted, err)
	case errors.Is(err, context.DeadlineExceeded) || isTimeout(err):
		if !errors.Is(err, context.DeadlineExceeded) {
			err = fmt.Errorf("%w: %w", context.DeadlineExceeded, err)
		}
		return fail(stage, msgTimeout, err)
	default:
		return fail(stage, GenericMessage, err)
	}
}

func isTimeout(err error) bool {
	var t interface{ Timeout() bool }
	return errors.As(err, &t) && t.Timeout()
}
