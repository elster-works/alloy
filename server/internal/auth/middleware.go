package auth

import (
	"context"
	"net/http"

	"github.com/zekurio/alloy/server/internal/httpx"
)

type viewerKey struct{}

// Viewer returns the session a Require* middleware authenticated. It panics
// when the route has none, which is a wiring bug, not a request error.
func Viewer(r *http.Request) *SessionData {
	data, ok := r.Context().Value(viewerKey{}).(*SessionData)
	if !ok {
		panic("auth: Viewer called on a route without a Require middleware")
	}
	return data
}

// ViewerID returns the id of the user a Require* middleware authenticated.
func ViewerID(r *http.Request) string { return Viewer(r).User.ID }

func (s *Sessions) require(check func(*User) error) httpx.Middleware {
	return func(next httpx.HandlerFunc) httpx.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) error {
			data, err := s.Get(r)
			if err != nil {
				return err
			}
			if data == nil {
				return httpx.Unauthorized()
			}
			if err := check(&data.User); err != nil {
				return err
			}
			ctx := context.WithValue(r.Context(), viewerKey{}, data)
			return next(w, r.WithContext(ctx))
		}
	}
}

// Require admits a session of an active account: 401 without a session, 403
// for a disabled account.
func (s *Sessions) Require() httpx.Middleware {
	return s.require(func(u *User) error {
		if !u.Active() {
			return httpx.Forbidden()
		}
		return nil
	})
}

// RequireAny admits any session, including one of a disabled account. Only
// the routes a disabled account needs (reactivate, delete) use it.
func (s *Sessions) RequireAny() httpx.Middleware {
	return s.require(func(*User) error { return nil })
}

// RequireAdmin admits a session of an active admin: 401 without a session,
// 403 otherwise.
func (s *Sessions) RequireAdmin() httpx.Middleware {
	return s.require(func(u *User) error {
		if !u.Active() || !u.IsAdmin() {
			return httpx.Forbidden()
		}
		return nil
	})
}

// BrowseGate guards the routes marked x-browse-gated in the spec. While the
// instance requires sign-in to browse (required returns true), they need a
// session of an active account and answer 401 otherwise; when it does not,
// they are public.
func (s *Sessions) BrowseGate(required func() bool) httpx.Middleware {
	return func(next httpx.HandlerFunc) httpx.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) error {
			if !required() {
				return next(w, r)
			}
			data, err := s.Get(r)
			if err != nil {
				return err
			}
			if data == nil || !data.User.Active() {
				return httpx.Unauthorized()
			}
			return next(w, r)
		}
	}
}
