package uploads

import "sync"

// Activity is a per-clip gate shared with the media worker. Part writes
// hold it shared so they can stream in parallel. Initiate, completion,
// cancellation, discard, finalize, fail, expiry cleanup and clip deletion
// hold it exclusively. Clip ids are lowercase (from the database or a validated
// request), so the map keys on them as given.
type Activity struct {
	mu    sync.Mutex
	locks map[string]*activityLock
}

type activityLock struct {
	rw   sync.RWMutex
	refs int
}

func (a *Activity) withLock(clipID string, shared bool, fn func() error) error {
	a.mu.Lock()
	if a.locks == nil {
		a.locks = make(map[string]*activityLock)
	}
	l := a.locks[clipID]
	if l == nil {
		l = &activityLock{}
		a.locks[clipID] = l
	}
	l.refs++
	a.mu.Unlock()
	defer func() {
		a.mu.Lock()
		l.refs--
		if l.refs == 0 {
			delete(a.locks, clipID)
		}
		a.mu.Unlock()
	}()

	if shared {
		l.rw.RLock()
		defer l.rw.RUnlock()
	} else {
		l.rw.Lock()
		defer l.rw.Unlock()
	}
	return fn()
}

// Exclusive waits for in-flight parts and keeps new ones out during fn.
// A worker without an upload service has no gate.
func (a *Activity) Exclusive(clipID string, fn func() error) error {
	if a == nil {
		return fn()
	}
	return a.withLock(clipID, false, fn)
}
