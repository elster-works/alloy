package auth

import (
	"net/http"
	"time"

	"github.com/elster-works/funkbild/server/internal/httpx"
)

// RateLimits holds the two per-IP buckets the auth and account operations
// share. The spec's x-rate-limit names them: operations on the same bucket
// count against one limit, so every handler package must use these
// instances rather than limiters of its own.
type RateLimits struct {
	// Standard is the shared auth bucket: 30 requests per minute per IP.
	Standard httpx.Middleware
	// Strict is the strict auth bucket: 10 requests per minute per IP, for
	// the operations that start a sign-in or sign-up.
	Strict httpx.Middleware
}

// NewRateLimits creates the shared buckets, keyed by the client IP the
// session store resolves (which honours trusted proxies).
func NewRateLimits(sessions *Sessions) RateLimits {
	key := func(r *http.Request) string { return sessions.ClientIP(r) }
	return RateLimits{
		Standard: httpx.NewRateLimiter(time.Minute, 30).Limit(key),
		Strict:   httpx.NewRateLimiter(time.Minute, 10).Limit(key),
	}
}
