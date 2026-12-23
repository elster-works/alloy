// Package httpx is the server's thin layer over net/http: the route table,
// the error model from api/README.md, JSON encoding and decoding, and the
// middleware every request passes through.
package httpx

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"syscall"
)

var connectionClose = headerValue("close")

// Error is an API error. A handler returns one (or any error wrapping one)
// and the router renders it as
//
//	{ "error": { "code": "...", "message": "...", "details": ... } }
//
// Any other error is logged and rendered as a 500 with the request id.
type Error struct {
	Status  int
	Code    string
	Message string
	// Details is optional, code-specific JSON.
	Details any
	// RetryAfterSec sets the Retry-After header when positive.
	RetryAfterSec int
	// Challenge sets the WWW-Authenticate header when not empty.
	Challenge string
	// Cause is logged, never sent.
	Cause error
}

func (e *Error) Error() string {
	if e.Cause != nil {
		return fmt.Sprintf("%d %s: %s: %v", e.Status, e.Code, e.Message, e.Cause)
	}
	return fmt.Sprintf("%d %s: %s", e.Status, e.Code, e.Message)
}

func (e *Error) Unwrap() error { return e.Cause }

// WithCode returns a copy with a more specific code, for cases a client must
// tell apart from the generic one: httpx.Conflict("...").WithCode("username_taken").
func (e *Error) WithCode(code string) *Error {
	out := *e
	out.Code = code
	return &out
}

// WithDetails returns a copy carrying code-specific details.
func (e *Error) WithDetails(details any) *Error {
	out := *e
	out.Details = details
	return &out
}

// WithChallenge returns a copy that tells the client how to authenticate.
func (e *Error) WithChallenge(challenge string) *Error {
	out := *e
	out.Challenge = challenge
	return &out
}

// WithCause returns a copy carrying an underlying error for the log.
func (e *Error) WithCause(cause error) *Error {
	out := *e
	out.Cause = cause
	return &out
}

// NewError builds an error with an explicit status and code.
func NewError(status int, code, message string) *Error {
	return &Error{Status: status, Code: code, Message: message}
}

func BadRequest(message string) *Error {
	return NewError(http.StatusBadRequest, "bad_request", message)
}

func InvalidCursor() *Error {
	return NewError(http.StatusBadRequest, "invalid_cursor", "Invalid cursor")
}

func Unauthorized() *Error {
	return NewError(http.StatusUnauthorized, "unauthorized", "Unauthorized")
}

func Forbidden() *Error {
	return NewError(http.StatusForbidden, "forbidden", "Forbidden")
}

// NotFound takes an optional message; the default is "Not found".
func NotFound(message ...string) *Error {
	text := "Not found"
	if len(message) > 0 {
		text = message[0]
	}
	return NewError(http.StatusNotFound, "not_found", text)
}

func Conflict(message string) *Error {
	return NewError(http.StatusConflict, "conflict", message)
}

func Gone(message string) *Error {
	return NewError(http.StatusGone, "gone", message)
}

func PayloadTooLarge(message string) *Error {
	return NewError(http.StatusRequestEntityTooLarge, "payload_too_large", message)
}

func UnsupportedMediaType(message string) *Error {
	return NewError(http.StatusUnsupportedMediaType, "unsupported_media_type", message)
}

func TooManyRequests(retryAfterSec int) *Error {
	e := NewError(http.StatusTooManyRequests, "rate_limited", "Too many requests")
	e.RetryAfterSec = retryAfterSec
	return e
}

func NotImplemented(message string) *Error {
	return NewError(http.StatusNotImplemented, "not_implemented", message)
}

func InsufficientStorage(message string) *Error {
	return NewError(http.StatusInsufficientStorage, "insufficient_storage", message)
}

// Internal wraps an unexpected failure. Returning the bare error from a
// handler has the same effect; use this to attach context.
func Internal(cause error) *Error {
	return &Error{
		Status:  http.StatusInternalServerError,
		Code:    "internal",
		Message: "Internal Server Error",
		Cause:   cause,
	}
}

// Issue is one validation problem: a dotted field path and what is wrong.
type Issue struct {
	Path    string `json:"path"`
	Message string `json:"message"`
}

// ValidationFailed is the 400 for a request that parsed but broke the
// operation's rules. where names the part: "request body", "query
// parameters", "path parameters".
func ValidationFailed(where string, issues ...Issue) *Error {
	message := "Invalid " + where + "."
	if len(issues) > 0 {
		first := issues[0]
		if first.Path == "" {
			message = "Invalid " + where + ": " + first.Message
		} else {
			message = "Invalid " + where + ": " + first.Path + ": " + first.Message
		}
	}
	return &Error{
		Status:  http.StatusBadRequest,
		Code:    "validation_failed",
		Message: message,
		Details: map[string]any{"issues": issues},
	}
}

// AsError extracts the API error from err, if it wraps one.
func AsError(err error) (*Error, bool) {
	return errors.AsType[*Error](err)
}

type errorBody struct {
	Error errorPayload `json:"error"`
}

type errorPayload struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Details any    `json:"details,omitempty"`
}

// StatusClientClosedRequest is the status recorded when the client
// disconnected before the response was written.
const StatusClientClosedRequest = 499

// clientGone reports whether a write error only says the client hung up or
// stopped reading until a deadline fired.
func clientGone(err error) bool {
	return errors.Is(err, syscall.EPIPE) || errors.Is(err, syscall.ECONNRESET) ||
		errors.Is(err, os.ErrDeadlineExceeded) || errors.Is(err, ErrStreamStopped)
}

// WriteError renders err. An error that is not an *Error, or any 5xx but 501,
// which only says what the caller asked for, is logged with the request's id; a
// 500's message carries that id so a user can quote it.
func WriteError(w http.ResponseWriter, r *http.Request, err error) {
	// A handler that fails after its response started cannot send another
	// one; writing it anyway only corrupts the response on the wire. A
	// client that hung up is not worth a log line either.
	if req := requestFrom(r.Context()); req != nil && req.status.status != 0 {
		if r.Context().Err() == nil && !clientGone(err) {
			logger(r.Context()).Error("request error after the response started", "err", err)
		}
		return
	}
	// The client stalled sending its body past the deadline. Whatever the
	// handler made of the failed read (a malformed-JSON 400, an interrupted
	// upload), the fault is the client's: 408 without a body, not logged.
	// net/http then closes the connection, as the body was not read. It is
	// checked first because the failed read also cancels the request's
	// context. Only the body's own flag counts: a deadline error from an
	// outbound call the handler made is still the server's problem.
	if BodyTimedOut(r) {
		w.Header()["Connection"] = connectionClose
		w.WriteHeader(http.StatusRequestTimeout)
		return
	}
	// The client went away mid-request and the handler's work was cancelled
	// with it. Nobody reads the response; record the nginx-style 499 for the
	// access log instead of reporting a server error.
	if r.Context().Err() != nil && errors.Is(err, context.Canceled) {
		w.WriteHeader(StatusClientClosedRequest)
		return
	}
	apiErr, ok := AsError(err)
	var maxBytes *http.MaxBytesError
	switch {
	case ok:
	case errors.As(err, &maxBytes):
		apiErr = PayloadTooLarge("Request body is too large")
	default:
		apiErr = Internal(err)
	}

	requestID := RequestID(r.Context())
	if apiErr.Status >= 500 && apiErr.Status != http.StatusNotImplemented {
		logger(r.Context()).Error("unhandled request error", "err", err)
		if apiErr.Code == "internal" && requestID != "" {
			apiErr = &Error{
				Status:  apiErr.Status,
				Code:    apiErr.Code,
				Message: "Internal Server Error (request " + requestID + ")",
			}
		}
	}

	if apiErr.RetryAfterSec > 0 {
		w.Header().Set("Retry-After", strconv.Itoa(apiErr.RetryAfterSec))
	}
	if apiErr.Challenge != "" {
		w.Header().Set("WWW-Authenticate", apiErr.Challenge)
	}
	body := errorBody{Error: errorPayload{
		Code:    apiErr.Code,
		Message: apiErr.Message,
		Details: apiErr.Details,
	}}
	if writeErr := JSON(w, apiErr.Status, body); writeErr != nil {
		logger(r.Context()).Error("write error response", "err", writeErr)
	}
}
