package accounts

import (
	"context"
	"net/http"
	"sync"

	"github.com/zekurio/alloy/server/internal/httpx"
)

// AccountDeletionInProgress is the 409 for a change that must not run while
// the account is being deleted (reactivating it, an admin setting it
// active).
func AccountDeletionInProgress() *httpx.Error {
	return httpx.NewError(http.StatusConflict, "account_deletion_in_progress",
		"Account deletion is in progress.")
}

// DeletionState coordinates account deletion within the process, keyed by
// user id as the database returns it or a validated request carries it
// (lowercase). Concurrent deletions of one account share one run and its
// result, while short reactivation mutations either finish before the
// deletion starts or are refused for as long as it runs. Postgres also guards against reactivation between
// attempts or after a restart.
type DeletionState struct {
	mu         sync.Mutex
	active     map[string]*deletionRun
	activities map[string]*activity
}

type deletionRun struct {
	done   chan struct{}
	result DeletionResult
	err    error
	// joined counts the callers that joined the run (under mu; for tests).
	joined int
}

// activity counts the guarded mutations running for one account; drained
// closes when the count drops to zero.
type activity struct {
	count   int
	drained chan struct{}
}

// NewDeletionState returns an empty state.
func NewDeletionState() *DeletionState {
	return &DeletionState{
		active:     map[string]*deletionRun{},
		activities: map[string]*activity{},
	}
}

// Run runs op as the deletion of userID, or joins the deletion already
// running for it and returns that run's result. A new run first waits for
// the guarded mutations in flight to finish; new ones are refused from the
// moment it is registered.
//
// The run is not cancelled when the request that started it goes away: it
// keeps going to the end, so a half-deleted account is never left behind by
// a closed tab. A joining caller whose ctx ends stops waiting and gets
// ctx.Err().
func (s *DeletionState) Run(ctx context.Context, userID string, op func(ctx context.Context) (DeletionResult, error)) (DeletionResult, error) {
	s.mu.Lock()
	if run := s.active[userID]; run != nil {
		run.joined++
		s.mu.Unlock()
		select {
		case <-run.done:
			return run.result, run.err
		case <-ctx.Done():
			return 0, ctx.Err()
		}
	}
	run := &deletionRun{done: make(chan struct{})}
	s.active[userID] = run
	var drained chan struct{}
	if a := s.activities[userID]; a != nil {
		drained = a.drained
	}
	s.mu.Unlock()

	defer func() {
		s.mu.Lock()
		if s.active[userID] == run {
			delete(s.active, userID)
		}
		s.mu.Unlock()
		close(run.done)
	}()
	if drained != nil {
		<-drained
	}
	run.result, run.err = op(context.WithoutCancel(ctx))
	return run.result, run.err
}

// Active reports whether a deletion of userID is running.
func (s *DeletionState) Active(userID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.active[userID] != nil
}

// WithInactive runs fn unless a deletion of userID is running, in which case
// it returns ok false without calling fn. A deletion that starts while fn
// runs waits for it to return.
func (s *DeletionState) WithInactive(userID string, fn func() error) (ok bool, err error) {
	s.mu.Lock()
	if s.active[userID] != nil {
		s.mu.Unlock()
		return false, nil
	}
	a := s.activities[userID]
	if a == nil {
		a = &activity{drained: make(chan struct{})}
		s.activities[userID] = a
	}
	a.count++
	s.mu.Unlock()

	defer func() {
		s.mu.Lock()
		a.count--
		if a.count == 0 {
			close(a.drained)
			delete(s.activities, userID)
		}
		s.mu.Unlock()
	}()
	return true, fn()
}

// DeletionGuard runs fn unless the account is being deleted, which answers
// AccountDeletionInProgress. reactivateMe, the cookie reactivation route and
// an admin's status: active change run their mutation inside it.
func (s *Service) DeletionGuard(userID string, fn func() error) error {
	ok, err := s.deletions.WithInactive(userID, fn)
	if !ok {
		return AccountDeletionInProgress()
	}
	return err
}
