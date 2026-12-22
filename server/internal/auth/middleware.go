package auth

import (
	"context"
	"net/http"

	"github.com/elster-works/funkbild/server/internal/httpx"
)

type viewerKey struct{}

// viewer is the caller a Require* middleware admitted and the rule that did, so
// a long-lived request can be held to it again.
type viewer struct {
	data *SessionData
	rule rule
	// outer is what an earlier Require* middleware of the route admitted.
	outer *viewer
}

func viewerOf(r *http.Request) *viewer {
	v, _ := r.Context().Value(viewerKey{}).(*viewer)
	return v
}

// Viewer returns the session a Require* middleware authenticated. It panics
// when the route has none, which is a wiring bug, not a request error.
func Viewer(r *http.Request) *SessionData {
	v := viewerOf(r)
	if v == nil {
		panic("auth: Viewer called on a route without a Require middleware")
	}
	return v.data
}

// ViewerID returns the id of the user a Require* middleware authenticated.
func ViewerID(r *http.Request) string { return Viewer(r).User.ID }

// EffectivePerms returns the effective permissions of the authenticated caller.
func EffectivePerms(r *http.Request) PermSet { return Viewer(r).EffectivePerms() }

// EffectiveUser returns a copy of the authenticated user whose Perms is
// clamped to the request's effective permissions.
func EffectiveUser(r *http.Request) *User { return Viewer(r).EffectiveUser() }

// rule is what one Require* middleware asks of the caller.
type rule struct {
	// cookie and bearer are the credentials it reads.
	cookie, bearer bool
	// anyStatus also admits an account that is not active.
	anyStatus bool
	// perms is empty when an active account suffices.
	perms []string
}

func (u rule) access() *httpx.Access {
	access := &httpx.Access{Cookie: u.cookie, Bearer: u.bearer, Required: true}
	if len(u.perms) > 0 {
		access.Permissions = [][]string{u.perms}
	}
	return access
}

func (u rule) check(d *SessionData) error {
	if u.anyStatus {
		return nil
	}
	return d.Require(u.perms...)
}

// Require returns nil when the account is active and the request holds one of
// perms, or perms is empty. Otherwise it returns the 403, which tells a Bearer
// client whose token is too narrow what to ask for.
func (d *SessionData) Require(perms ...string) error {
	if !d.User.Active() {
		return httpx.Forbidden()
	}
	if len(perms) == 0 || d.EffectivePerms().HasAny(perms...) {
		return nil
	}
	if d.IsBearer() {
		return withScopeChallenge(httpx.Forbidden(), d, perms)
	}
	return httpx.Forbidden()
}

func (s *Sessions) require(u rule) httpx.Middleware {
	return httpx.Middleware{Access: u.access(), Wrap: func(next httpx.HandlerFunc) httpx.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) error {
			data, err := s.lookup(r, u.cookie, u.bearer)
			if err != nil {
				return err
			}
			if data == nil {
				if u.bearer {
					return UnauthorizedBearer(r)
				}
				return httpx.Unauthorized()
			}
			if err := u.check(data); err != nil {
				return err
			}
			admitted := &viewer{data: data, rule: u, outer: viewerOf(r)}
			return next(w, r.WithContext(context.WithValue(r.Context(), viewerKey{}, admitted)))
		}
	}}
}

// StillAllowed reports whether the route's Require* middleware would admit the
// caller again now. It reads the credential, the account and its groups from
// the database. Long-lived responses such as event streams authenticate once,
// then poll this to notice a sign-out, a revocation, expiry, a disabled
// account or a lost permission.
func (s *Sessions) StillAllowed(r *http.Request) (bool, error) {
	admitted := viewerOf(r)
	if admitted == nil {
		panic("auth: StillAllowed called on a route without a Require middleware")
	}
	data, err := s.reload(r.Context(), admitted.data)
	if err != nil || data == nil {
		return false, err
	}
	for v := admitted; v != nil; v = v.outer {
		if v.rule.check(data) != nil {
			return false, nil
		}
	}
	return true, nil
}

// RequireWeb admits an active browser cookie session only (never Bearer
// tokens) that holds at least one of perms, if any are given. Used for account
// security, token/session management, and destructive account actions.
func (s *Sessions) RequireWeb(perms ...string) httpx.Middleware {
	return s.require(rule{cookie: true, perms: perms})
}

// RequireWebAny admits any browser cookie session, including one of a disabled
// account. Only the routes a disabled account needs (reactivate, delete) use it.
func (s *Sessions) RequireWebAny() httpx.Middleware {
	return s.require(rule{cookie: true, anyStatus: true})
}

// RequireBearer admits any active Bearer token (device session or personal API
// token). Cookies are rejected.
func (s *Sessions) RequireBearer() httpx.Middleware {
	return s.require(rule{bearer: true})
}

// RequireActive admits any active session (web cookie or Bearer token)
// regardless of specific permissions.
func (s *Sessions) RequireActive() httpx.Middleware {
	return s.require(rule{cookie: true, bearer: true})
}

// RequirePerm admits an active session (web cookie or Bearer token) whose
// effective permissions include perm.
func (s *Sessions) RequirePerm(perm string) httpx.Middleware {
	return s.RequireAnyPerm(perm)
}

// RequireAnyPerm admits an active session (web cookie or Bearer token) whose
// effective permissions include at least one of perms.
func (s *Sessions) RequireAnyPerm(perms ...string) httpx.Middleware {
	return s.require(rule{cookie: true, bearer: true, perms: perms})
}

// Optional marks a route that also answers without a session but reads the one
// the request carries, web cookie or Bearer token, through Get, GetBearer or
// ReadViewer.
func (s *Sessions) Optional() httpx.Middleware {
	return optional(httpx.Access{Cookie: true, Bearer: true})
}

// OptionalWeb is Optional for a route that reads only the browser cookie
// session.
func (s *Sessions) OptionalWeb() httpx.Middleware {
	return optional(httpx.Access{Cookie: true})
}

func optional(access httpx.Access) httpx.Middleware {
	return httpx.Middleware{
		Access: &access,
		Wrap:   func(next httpx.HandlerFunc) httpx.HandlerFunc { return next },
	}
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
	access := &httpx.Access{Cookie: true, Bearer: true, BrowsePermissions: [][]string{perms}}
	return httpx.Middleware{Access: access, Wrap: func(next httpx.HandlerFunc) httpx.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) error {
			if !required() {
				return next(w, r)
			}
			data, err := s.lookup(r, true, true)
			if err != nil {
				return err
			}
			if data != nil && data.User.Active() {
				if data.EffectivePerms().HasAny(perms...) {
					return next(w, r)
				}
				if data.IsBearer() {
					return withScopeChallenge(httpx.Unauthorized(), data, perms)
				}
			}
			return UnauthorizedBearer(r)
		}
	}}
}
