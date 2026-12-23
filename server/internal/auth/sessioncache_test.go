package auth

import (
	"testing"
	"time"
)

// What a lookup read before an invalidation may be out of date, so it must not
// be cached after it.
func TestCacheRefusesReadsFromBeforeAnInvalidation(t *testing.T) {
	now := time.Now()
	data := &SessionData{}
	data.Session.ID, data.User.ID = "session", "user"
	for name, invalidate := range map[string]func(*Sessions){
		"user":    func(s *Sessions) { s.InvalidateUser("user") },
		"session": func(s *Sessions) { s.InvalidateSession("session") },
		"token":   func(s *Sessions) { s.InvalidateTokenHash("hash") },
		"all":     func(s *Sessions) { s.InvalidateAll() },
	} {
		s := &Sessions{}
		s.EnableCache(time.Minute, 10)
		_, epoch := s.cacheGet("hash", now)
		invalidate(s)
		s.cachePut("hash", data, now, epoch)
		cached, epoch := s.cacheGet("hash", now)
		if cached != nil {
			t.Errorf("%s: cached a read from before the invalidation", name)
		}
		s.cachePut("hash", data, now, epoch)
		if cached, _ := s.cacheGet("hash", now); cached == nil {
			t.Errorf("%s: a fresh read is not cached", name)
		}
	}
}
