package httpx

import (
	"fmt"
	"math"
	"net/http"
	"strconv"
	"sync"
	"time"
)

const maxRateBuckets = 100_000

// RateLimiter is a fixed-window counter per key. It is in-memory on purpose:
// one server process owns request handling (the media queue assumes the
// same), so there is nothing to share it with.
type RateLimiter struct {
	window     time.Duration
	max        int
	policyHdr  []string
	maxBuckets int

	mu      sync.Mutex
	buckets map[string]*rateBucket
	sweepAt time.Time
	now     func() time.Time
}

type rateBucket struct {
	count   int
	resetAt time.Time
}

// NewRateLimiter allows max requests per window for each key.
func NewRateLimiter(window time.Duration, maxReq int) *RateLimiter {
	windowSec := max(1, int(math.Ceil(window.Seconds())))
	return &RateLimiter{
		window:     window,
		max:        maxReq,
		policyHdr:  headerValue(fmt.Sprintf("%d;w=%d", maxReq, windowSec)),
		maxBuckets: maxRateBuckets,
		buckets:    map[string]*rateBucket{},
		now:        time.Now,
	}
}

// Allow counts one request for key. When the key is over its limit it returns
// false and the seconds until the window resets (at least 1).
func (l *RateLimiter) Allow(key string) (ok bool, retryAfterSec int) {
	ok, _, resetSec := l.allowInfo(key)
	if ok {
		return true, 0
	}
	return false, resetSec
}

func (l *RateLimiter) allowInfo(key string) (ok bool, remaining, resetSec int) {
	now := l.now()
	l.mu.Lock()
	defer l.mu.Unlock()

	// Expired buckets are swept inline, at most once per window (or minute),
	// or immediately when the table reaches its memory cap.
	if now.After(l.sweepAt) || len(l.buckets) >= l.maxBuckets {
		for k, bucket := range l.buckets {
			if !bucket.resetAt.After(now) {
				delete(l.buckets, k)
			}
		}
		l.sweepAt = now.Add(min(l.window, time.Minute))
	}

	bucket := l.buckets[key]
	if bucket == nil || !bucket.resetAt.After(now) {
		// If still at capacity after sweeping expired entries, drop one
		// existing entry so memory remains bounded under distributed floods.
		if bucket == nil && len(l.buckets) >= l.maxBuckets {
			for k := range l.buckets {
				delete(l.buckets, k)
				break
			}
		}
		bucket = &rateBucket{resetAt: now.Add(l.window)}
		l.buckets[key] = bucket
	}
	bucket.count++
	resetSec = max(1, int(math.Ceil(bucket.resetAt.Sub(now).Seconds())))
	if bucket.count > l.max {
		return false, 0, resetSec
	}
	return true, l.max - bucket.count, resetSec
}

// Limit is middleware that counts each request against the limiter under
// key(r). An empty key (for example, an unknown client address) is not
// limited. Several routes may share one limiter to share its buckets.
func (l *RateLimiter) Limit(key func(r *http.Request) string) Middleware {
	return Middleware{Wrap: func(next HandlerFunc) HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) error {
			if k := key(r); k != "" {
				ok, remaining, resetSec := l.allowInfo(k)
				h := w.Header()
				h["Ratelimit-Policy"] = l.policyHdr
				h["Ratelimit"] = []string{
					"limit=" + strconv.Itoa(l.max) +
						", remaining=" + strconv.Itoa(remaining) +
						", reset=" + strconv.Itoa(resetSec),
				}
				if !ok {
					return TooManyRequests(resetSec)
				}
			}
			return next(w, r)
		}
	}}
}
