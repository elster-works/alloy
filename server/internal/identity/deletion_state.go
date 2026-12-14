package identity

import (
	"context"
	"sync"
)

// DeletionState coordinates account deletion with reactivations and new
// uploads in this process. Postgres also guards against reactivation between
// attempts or after a restart. Keys are lowercase user IDs.
type DeletionState struct {
	mu         sync.Mutex
	active     map[string]*deletionRun
	activities map[string]*accountActivity
}

type deletionRun struct {
	done    chan struct{}
	deleted bool
	err     error
}

type accountActivity struct {
	count   int
	drained chan struct{}
}

func NewDeletionState() *DeletionState {
	return &DeletionState{
		active:     map[string]*deletionRun{},
		activities: map[string]*accountActivity{},
	}
}

// Run starts one deletion per account. New mutations are refused while the
// existing ones finish. A closed tab cannot interrupt the deletion, but a
// joining caller may stop waiting for its result.
func (s *DeletionState) Run(ctx context.Context, userID string, op func(context.Context) (bool, error)) (bool, error) {
	s.mu.Lock()
	if run := s.active[userID]; run != nil {
		s.mu.Unlock()
		select {
		case <-run.done:
			return run.deleted, run.err
		case <-ctx.Done():
			return false, ctx.Err()
		}
	}
	run := &deletionRun{done: make(chan struct{})}
	s.active[userID] = run
	activity := s.activities[userID]
	s.mu.Unlock()

	defer func() {
		s.mu.Lock()
		delete(s.active, userID)
		close(run.done)
		s.mu.Unlock()
	}()
	if activity != nil {
		<-activity.drained
	}
	run.deleted, run.err = op(context.WithoutCancel(ctx))
	return run.deleted, run.err
}

// BeginActivity returns nil if deletion is in progress. Otherwise the caller
// defers the returned function so deletion waits for this mutation.
func (s *DeletionState) BeginActivity(userID string) func() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.active[userID] != nil {
		return nil
	}
	a := s.activities[userID]
	if a == nil {
		a = &accountActivity{drained: make(chan struct{})}
		s.activities[userID] = a
	}
	a.count++
	return func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		a.count--
		if a.count == 0 {
			close(a.drained)
			delete(s.activities, userID)
		}
	}
}
