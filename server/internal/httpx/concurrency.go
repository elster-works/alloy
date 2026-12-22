package httpx

import (
	"net/http"
	"sync"
)

// ConcurrencyLimiter caps how many requests per key run at once, for
// long-lived responses (event streams, archive downloads) where a request
// rate limit says nothing about how many are open. In memory, like
// RateLimiter: one process serves every request.
type ConcurrencyLimiter struct {
	max        int
	retryAfter int

	mu   sync.Mutex
	open map[string]int
}

// NewConcurrencyLimiter allows limit concurrent requests per key; a request
// over the cap is told to retry after retryAfterSec seconds.
func NewConcurrencyLimiter(limit, retryAfterSec int) *ConcurrencyLimiter {
	return &ConcurrencyLimiter{max: limit, retryAfter: max(retryAfterSec, 1), open: map[string]int{}}
}

// Acquire takes a slot for key, or reports false when key holds the limit
// already. Every successful Acquire needs one Release.
func (l *ConcurrencyLimiter) Acquire(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.open[key] >= l.max {
		return false
	}
	l.open[key]++
	return true
}

// Release returns key's slot.
func (l *ConcurrencyLimiter) Release(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if n := l.open[key]; n > 1 {
		l.open[key] = n - 1
	} else {
		delete(l.open, key)
	}
}

// Limit is middleware holding a slot under key(r) for as long as the
// handler runs; over the cap it answers 429 rate_limited with Retry-After.
// An empty key is not limited, and neither is HEAD: its response ends with the
// headers.
func (l *ConcurrencyLimiter) Limit(key func(r *http.Request) string) Middleware {
	return Middleware{Wrap: func(next HandlerFunc) HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) error {
			k := key(r)
			if k == "" || r.Method == http.MethodHead {
				return next(w, r)
			}
			if !l.Acquire(k) {
				return TooManyRequests(l.retryAfter)
			}
			defer l.Release(k)
			return next(w, r)
		}
	}}
}
