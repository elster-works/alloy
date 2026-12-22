// Package clipopstest has stand-ins for the collaborators clipops declares
// as interfaces, for tests of clipops and of the handlers on top of it.
package clipopstest

import (
	"context"
	"log/slog"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/elster-works/funkbild/server/internal/clips"
	"github.com/elster-works/funkbild/server/internal/db"
	"github.com/elster-works/funkbild/server/internal/storage"
	"github.com/elster-works/funkbild/server/internal/testutil"
	"github.com/elster-works/funkbild/server/internal/uploads"
)

// Media tracks worker wake-ups and cancellations without starting a worker.
type Media struct {
	mu      sync.Mutex
	wakes   int
	stopped []string
	// BeforeStop may pause a deletion to inspect its committed state.
	BeforeStop func(context.Context, string) error
}

func (m *Media) Wake() {
	m.mu.Lock()
	m.wakes++
	m.mu.Unlock()
}

func (m *Media) WithClipMediaStopped(ctx context.Context, clipID string, fn func() error) error {
	if m.BeforeStop != nil {
		if err := m.BeforeStop(ctx, clipID); err != nil {
			return err
		}
	}
	m.mu.Lock()
	m.stopped = append(m.stopped, clipID)
	m.mu.Unlock()
	return fn()
}

// Snapshot returns the wake count and the clips stopped so far.
func (m *Media) Snapshot() (wakes int, stopped []string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.wakes, append([]string(nil), m.stopped...)
}

// CheckQueued verifies the committed request as well as the worker wake-up.
func (m *Media) CheckQueued(t testing.TB, q db.Querier, clipID string, force bool) {
	t.Helper()
	got := testutil.Value[bool](t, q, `select encode_request_force from clip
		where id = $1 and encode_request_id is not null and encode_run_after is not null`, clipID)
	if wakes, _ := m.Snapshot(); wakes == 0 || got != force {
		t.Fatalf("clip %s: wakes %d, force %v, want force %v", clipID, wakes, got, force)
	}
}

// NewUploads uses the real clip deletion path with m as the media gate.
func NewUploads(pool *pgxpool.Pool, st *storage.Storage, hub *clips.Hub, m *Media, log *slog.Logger) *uploads.Service {
	return uploads.New(uploads.Options{Pool: pool, Storage: st, Hub: hub, Media: m, Logger: log})
}

// Claim is one ClaimClipPublishedDeliveries call.
type Claim struct {
	ClipID, DedupKey string
	// InTx reports whether the claim ran on a transaction rather than the
	// pool.
	InTx bool
}

// Webhooks implements webhooks.Publisher and claims Result deliveries per call.
type Webhooks struct {
	mu     sync.Mutex
	Result int
	Claims []Claim
	Woken  []int
}

func (w *Webhooks) ClaimClipPublishedDeliveries(_ context.Context, q db.Querier, clipID, dedupKey string) (int, error) {
	_, inTx := q.(interface{ Commit(context.Context) error })
	w.mu.Lock()
	defer w.mu.Unlock()
	w.Claims = append(w.Claims, Claim{ClipID: clipID, DedupKey: dedupKey, InTx: inTx})
	return w.Result, nil
}

func (w *Webhooks) WakeClaimedClipPublishedDeliveries(claimed int) {
	w.mu.Lock()
	w.Woken = append(w.Woken, claimed)
	w.mu.Unlock()
}

// Snapshot returns copies of the recorded calls.
func (w *Webhooks) Snapshot() (claims []Claim, woken []int) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]Claim(nil), w.Claims...), append([]int(nil), w.Woken...)
}

// SetResult sets how many deliveries later claims report.
func (w *Webhooks) SetResult(n int) {
	w.mu.Lock()
	w.Result = n
	w.mu.Unlock()
}
