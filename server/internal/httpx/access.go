package httpx

import (
	"context"
	"slices"
)

// Access is the rule an operation applies to its caller. The auth middleware
// sets it beside the check it describes, so tests can compare every registered
// route with what api/openapi.yaml declares.
type Access struct {
	// Cookie and Bearer are the credentials the operation reads. With neither,
	// it ignores the session.
	Cookie, Bearer bool
	// Required means a request without a session is refused.
	Required bool
	// Permissions is what the session must hold: one permission of each group.
	Permissions [][]string
	// BrowsePermissions has the same form and applies only while the instance
	// requires sign-in to browse. It is empty when the operation is not
	// browse-gated.
	BrowsePermissions [][]string
}

// and combines the rules of two middlewares that a request must both pass.
func (a Access) and(b Access) Access {
	return Access{
		Cookie:            a.Cookie && b.Cookie,
		Bearer:            a.Bearer && b.Bearer,
		Required:          a.Required || b.Required,
		Permissions:       slices.Concat(a.Permissions, b.Permissions),
		BrowsePermissions: slices.Concat(a.BrowsePermissions, b.BrowsePermissions),
	}
}

// combinedAccess is the rule of a route with these middlewares.
func combinedAccess(middleware []Middleware) Access {
	var out Access
	found := false
	for _, mw := range middleware {
		switch {
		case mw.Access == nil:
		case found:
			out = out.and(*mw.Access)
		default:
			out, found = *mw.Access, true
		}
	}
	return out
}

// RouteAccess returns the rule of the operation handling the request, or nil
// outside Observe and for requests that reached no registered operation.
func RouteAccess(ctx context.Context) *Access {
	if req := requestFrom(ctx); req != nil {
		return req.access
	}
	return nil
}
