package auth

import (
	"context"
	"net/http"

	"github.com/elster-works/funkbild/server/internal/httpx"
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

// EffectivePerms returns the effective permissions of the authenticated caller.
func EffectivePerms(r *http.Request) PermSet { return Viewer(r).EffectivePerms() }

// EffectiveUser returns a copy of the authenticated user whose Perms is
// clamped to the request's effective permissions.
func EffectiveUser(r *http.Request) *User { return Viewer(r).EffectiveUser() }

func (s *Sessions) requireWith(lookup func(*http.Request) (*SessionData, error), check func(*SessionData) error) httpx.Middleware {
	return func(next httpx.HandlerFunc) httpx.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) error {
			data, err := lookup(r)
			if err != nil {
				return err
			}
			if data == nil {
				return httpx.Unauthorized()
			}
			if err := check(data); err != nil {
				return err
			}
			ctx := context.WithValue(r.Context(), viewerKey{}, data)
			return next(w, r.WithContext(ctx))
		}
	}
}

// RequireWeb admits an active browser cookie session only (never Bearer
// tokens). Used for account security, token/session management, and
// destructive account actions.
func (s *Sessions) RequireWeb() httpx.Middleware {
	return s.requireWith(s.GetWeb, func(d *SessionData) error {
		if !d.User.Active() {
			return httpx.Forbidden()
		}
		return nil
	})
}

// RequireWebAny admits any browser cookie session, including one of a disabled
// account. Only the routes a disabled account needs (reactivate, delete) use it.
func (s *Sessions) RequireWebAny() httpx.Middleware {
	return s.requireWith(s.GetWeb, func(*SessionData) error { return nil })
}

// RequireBearer admits any active Bearer token (device session or personal API
// token). Cookies are rejected.
func (s *Sessions) RequireBearer() httpx.Middleware {
	return s.requireWith(s.GetBearer, func(d *SessionData) error {
		if !d.User.Active() {
			return httpx.Forbidden()
		}
		return nil
	})
}

// RequireActive admits any active session (web cookie or Bearer token)
// regardless of specific permissions.
func (s *Sessions) RequireActive() httpx.Middleware {
	return s.requireWith(s.Get, func(d *SessionData) error {
		if !d.User.Active() {
			return httpx.Forbidden()
		}
		return nil
	})
}

// RequirePerm admits an active session (web cookie or Bearer token) whose
// effective permissions include perm.
func (s *Sessions) RequirePerm(perm string) httpx.Middleware {
	return s.requireWith(s.Get, func(d *SessionData) error {
		if !d.User.Active() || !d.EffectivePerms().Has(perm) {
			return httpx.Forbidden()
		}
		return nil
	})
}

// RequireAnyPerm admits an active session (web cookie or Bearer token) whose
// effective permissions include at least one of perms.
func (s *Sessions) RequireAnyPerm(perms ...string) httpx.Middleware {
	return s.requireWith(s.Get, func(d *SessionData) error {
		if !d.User.Active() || !d.EffectivePerms().HasAny(perms...) {
			return httpx.Forbidden()
		}
		return nil
	})
}

// BrowseGate guards routes marked x-browse-gated in the spec. While the
// instance requires sign-in to browse (required returns true), they need an
// active session whose effective permissions include at least one of perms
// (defaulting to PermClipsRead when none are given) and answer 401 otherwise;
// when it does not, they are public.
func (s *Sessions) BrowseGate(required func() bool, perms ...string) httpx.Middleware {
	if len(perms) == 0 {
		perms = []string{PermClipsRead}
	}
	return func(next httpx.HandlerFunc) httpx.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) error {
			if !required() {
				return next(w, r)
			}
			data, err := s.Get(r)
			if err != nil {
				return err
			}
			if data == nil || !data.User.Active() || !data.EffectivePerms().HasAny(perms...) {
				return httpx.Unauthorized()
			}
			return next(w, r)
		}
	}
}
