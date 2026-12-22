package httpx

import (
	"fmt"
	"net/http"
	"sort"
	"strings"
)

// HandlerFunc is an http.HandlerFunc that reports failure by returning an
// error instead of writing one. Return an *Error for an API error; anything
// else becomes a logged 500. A handler that has started writing the body must
// return nil.
type HandlerFunc func(w http.ResponseWriter, r *http.Request) error

// Middleware wraps a handler. Route middleware runs in the order given:
// the first one listed is outermost.
type Middleware struct {
	Wrap func(next HandlerFunc) HandlerFunc
	// Access is the rule Wrap applies to the caller, or nil when it applies
	// none (a rate limit).
	Access *Access
}

// Route is one registered operation.
type Route struct {
	// OperationID matches the operationId in api/openapi.yaml.
	OperationID string
	Method      string
	// Path is relative to the router's prefix, in net/http pattern syntax
	// with {name} parameters.
	Path string
	// Pattern is the full ServeMux pattern.
	Pattern string
	// Access combines the rules of the route's middleware.
	Access Access
}

// Router is the API route table: an http.ServeMux plus the registry of
// operations, which tests compare against the OpenAPI document so the
// spec and the server cannot drift apart.
type Router struct {
	mux    *http.ServeMux
	prefix string
	routes *[]Route
	seen   map[string]bool
	// fallback answers requests outside /api that match no route.
	fallback *HandlerFunc
}

// NewRouter creates a route table whose paths all start with prefix, for
// example "/api/v1".
func NewRouter(prefix string) *Router {
	rt := &Router{
		mux:      http.NewServeMux(),
		prefix:   strings.TrimSuffix(prefix, "/"),
		routes:   &[]Route{},
		seen:     map[string]bool{},
		fallback: new(HandlerFunc),
	}
	// A catch-all keeps ServeMux from writing its own plain-text 404 and
	// 405, and lets one pattern match per request decide everything.
	rt.mux.HandleFunc("/", rt.unmatched)
	return rt
}

// Fallback sets the handler for requests outside /api that match no route,
// whatever their method: the web app. Without one they get a plain-text 404.
func (rt *Router) Fallback(handler HandlerFunc) {
	*rt.fallback = handler
}

// RouteOption adjusts one route.
type RouteOption func(*routeConfig)

type routeConfig struct {
	maxBody    int64
	middleware []Middleware
}

// MaxBody replaces the default request body limit (DefaultMaxBody) for a
// route. Zero or less removes the limit; the handler must then bound what it
// reads itself. A limit above the default also moves the body from the
// fixed receive deadline to the minimum-progress rule (Timeouts).
func MaxBody(bytes int64) RouteOption {
	return func(c *routeConfig) { c.maxBody = bytes }
}

// Use adds middleware to one route, inside the router's own.
func Use(mw ...Middleware) RouteOption {
	return func(c *routeConfig) { c.middleware = append(c.middleware, mw...) }
}

// Handle registers an operation. operationID must be the operationId of this
// method and path in api/openapi.yaml; registering one twice panics.
//
//	r.Handle("getClip", "GET", "/clips/{clipId}", h.getClip)
//
// A GET route also answers HEAD.
func (rt *Router) Handle(operationID, method, path string, handler HandlerFunc, opts ...RouteOption) {
	if rt.seen[operationID] {
		panic(fmt.Sprintf("httpx: operation %q registered twice", operationID))
	}
	rt.seen[operationID] = true

	config := routeConfig{maxBody: DefaultMaxBody}
	for _, opt := range opts {
		opt(&config)
	}

	chain := handler
	for i := len(config.middleware) - 1; i >= 0; i-- {
		if config.middleware[i].Wrap != nil {
			chain = config.middleware[i].Wrap(chain)
		}
	}

	access := combinedAccess(config.middleware)
	pattern := method + " " + rt.prefix + path
	*rt.routes = append(*rt.routes, Route{
		OperationID: operationID,
		Method:      method,
		Path:        path,
		Pattern:     pattern,
		Access:      access,
	})

	maxBody := config.maxBody
	// A route that takes more than the default body is an upload: its body
	// gets the progress rule instead of the fixed deadline (see Timeouts).
	streaming := maxBody <= 0 || maxBody > DefaultMaxBody
	rt.mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
		req := requestFrom(r.Context())
		if req != nil {
			req.access = &access
		}
		if r.Body != nil && r.Body != http.NoBody {
			if streaming && req != nil {
				req.body.startStream()
			}
			if maxBody > 0 {
				r.Body = http.MaxBytesReader(w, r.Body, maxBody)
			}
		}
		if err := chain(w, r); err != nil {
			WriteError(w, r, err)
		}
	})
}

// Mount registers a plain handler for a ServeMux pattern outside the
// operation registry: the web app, discovery and health probes. The pattern is
// used as given, without the router's prefix.
func (rt *Router) Mount(pattern string, handler HandlerFunc) {
	rt.mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
		if err := handler(w, r); err != nil {
			WriteError(w, r, err)
		}
	})
}

// Routes lists the registered operations, sorted by operation id.
func (rt *Router) Routes() []Route {
	out := append([]Route{}, *rt.routes...)
	sort.Slice(out, func(i, j int) bool { return out[i].OperationID < out[j].OperationID })
	return out
}

// ServeHTTP dispatches to the matching route. Under /api an unknown path or
// a known path with the wrong method answers with the standard error body;
// anywhere else the request goes to the fallback.
func (rt *Router) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	rt.mux.ServeHTTP(w, r)
}

func isAPIPath(path string) bool {
	return strings.HasPrefix(path, "/api/")
}

func (rt *Router) unmatched(w http.ResponseWriter, r *http.Request) {
	if isAPIPath(r.URL.Path) {
		if allow := rt.allowedMethods(r); allow != "" {
			w.Header().Set("Allow", allow)
			WriteError(w, r, NewError(http.StatusMethodNotAllowed, "method_not_allowed", "Method not allowed"))
			return
		}
		WriteError(w, r, NotFound())
		return
	}
	if handler := *rt.fallback; handler != nil {
		if err := handler(w, r); err != nil {
			WriteError(w, r, err)
		}
		return
	}
	PlainNotFound(w)
}

// allowedMethods lists the methods that would have matched the request's
// path. It runs only for requests that matched nothing.
func (rt *Router) allowedMethods(r *http.Request) string {
	var allowed []string
	for _, method := range [...]string{http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete} {
		if method == r.Method {
			continue
		}
		probe := *r
		probe.Method = method
		if _, pattern := rt.mux.Handler(&probe); pattern != "" && pattern != "/" {
			allowed = append(allowed, method)
			if method == http.MethodGet {
				allowed = append(allowed, http.MethodHead)
			}
		}
	}
	return strings.Join(allowed, ", ")
}

// PlainNotFound writes the plain-text 404 that paths outside /api answer
// with when nothing serves them.
func PlainNotFound(w http.ResponseWriter) {
	const body = "404 Not Found"
	header := w.Header()
	header.Set("Content-Type", "text/plain; charset=UTF-8")
	header.Set("Content-Length", "13")
	w.WriteHeader(http.StatusNotFound)
	w.Write([]byte(body)) //nolint:errcheck
}
