// Package storage is Funkbild's object storage: clip sources, renditions,
// thumbnails and user/game artwork on the local filesystem under three roots
// (clips, thumbnails, assets).
//
// Deleting an object is durable. Code that drops the last reference to an
// object records a storage_deletion row in the same transaction
// (EnqueueDeletion), and the DeletionWorker removes the bytes later, after
// re-checking that nothing references the key any more. Objects written
// before a row points at them are reserved first (ReserveWrites), so a write
// whose transaction never commits is cleaned up too.
package storage

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/elster-works/funkbild/server/internal/db"
	"github.com/elster-works/funkbild/server/internal/env"
)

// reservationDelay is long enough for a write and the transaction that
// attaches its object.
const reservationDelay = time.Minute

// Storage binds the three stores, the deletion ledger and the in-process
// write fences.
type Storage struct {
	Clips      *Store
	Thumbnails *Store
	// Assets holds user and game artwork; both share this root.
	Assets *Store
	// Deletions drains the deletion ledger. The composition root starts and
	// stops it.
	Deletions *DeletionWorker

	pool *pgxpool.Pool

	writesMu sync.Mutex
	writes   map[string]int
}

// New binds each namespace to its configured root once; storage paths are
// deploy-time configuration.
func New(cfg env.Storage, pool *pgxpool.Pool, log *slog.Logger) (*Storage, error) {
	s := &Storage{pool: pool, writes: map[string]int{}}
	var err error
	if s.Clips, err = NewStore(cfg.ClipsPath); err != nil {
		return nil, err
	}
	if s.Thumbnails, err = NewStore(cfg.ThumbnailsPath); err != nil {
		return nil, err
	}
	if s.Assets, err = NewStore(cfg.AssetsPath); err != nil {
		return nil, err
	}
	s.Deletions = newDeletionWorker(s, pool, log.With("scope", "storage-deletion"))
	return s, nil
}

// Store returns the store of a namespace.
func (s *Storage) Store(namespace Namespace) *Store {
	switch namespace {
	case NamespaceThumbnails:
		return s.Thumbnails
	case NamespaceAssets:
		return s.Assets
	}
	return s.Clips
}

// ForClipKey returns the store a clip-owned key lives in (see
// ClipKeyNamespace).
func (s *Storage) ForClipKey(key string) *Store {
	return s.Store(ClipKeyNamespace(key))
}

// EnqueueDeletions records intents outside any caller transaction and wakes
// the worker.
func (s *Storage) EnqueueDeletions(ctx context.Context, inputs []DeletionInput) error {
	if len(inputs) == 0 {
		return nil
	}
	if err := EnqueueDeletions(ctx, s.pool, inputs); err != nil {
		return err
	}
	s.Deletions.Wake()
	return nil
}

// EnqueueUnownedMediaAssets durably claims immutable media objects that were
// never attached to a row (see MediaAssetDeletionIntents) and returns how
// many it claimed.
func (s *Storage) EnqueueUnownedMediaAssets(ctx context.Context, keys, retained []string, reason string, source DeletionSource) (int, error) {
	intents := MediaAssetDeletionIntents(keys, retained, reason, source)
	if err := s.EnqueueDeletions(ctx, intents); err != nil {
		return 0, err
	}
	return len(intents), nil
}

// ---- Write fences and reservations ----

func writeIdentity(namespace Namespace, key string) string {
	return string(namespace) + "\x00" + strings.ToLower(key)
}

// beginWrite fences an object against the deletion worker until the
// returned function runs. Fences count, so overlapping writes to one key
// each hold it.
func (s *Storage) beginWrite(namespace Namespace, key string) (end func()) {
	identity := writeIdentity(namespace, key)
	s.writesMu.Lock()
	s.writes[identity]++
	s.writesMu.Unlock()
	return func() {
		s.writesMu.Lock()
		if s.writes[identity] <= 1 {
			delete(s.writes, identity)
		} else {
			s.writes[identity]--
		}
		s.writesMu.Unlock()
	}
}

// WriteActive reports whether a write to the object is in progress in this
// process. Keys compare without case.
func (s *Storage) WriteActive(namespace Namespace, key string) bool {
	s.writesMu.Lock()
	defer s.writesMu.Unlock()
	return s.writes[writeIdentity(namespace, key)] > 0
}

// ReserveWrites durably reserves objects before any of their bytes are
// written: a deletion intent per object, delayed by a minute. An object a
// row comes to point at is kept, since the worker adopts its reservation;
// one left behind because the write failed or the process died is deleted
// once the delay has passed and no media run holds its clip.
func (s *Storage) ReserveWrites(ctx context.Context, writes []ObjectRef, attemptID string) error {
	runAt := time.Now().Add(reservationDelay)
	intents := make([]DeletionInput, len(writes))
	for i, write := range writes {
		intents[i] = PrewriteDeletionIntent(write.Namespace, write.Key, attemptID, "")
		intents[i].RunAt = runAt
	}
	return s.EnqueueDeletions(ctx, intents)
}

// WithReservedWrites reserves objects for an operation that writes them and
// then attaches them in one transaction, which cancels the reservations
// through AdoptWrites. The objects stay fenced for the whole of fn, so the
// worker never takes one between its write and that transaction. Wake the
// worker for deletions fn queued only after this returns: before, the fence
// would just defer them.
func (s *Storage) WithReservedWrites(ctx context.Context, writes []ObjectRef, attemptID string, fn func() error) error {
	for _, write := range writes {
		end := s.beginWrite(write.Namespace, write.Key)
		defer end()
	}
	if err := s.ReserveWrites(ctx, writes, attemptID); err != nil {
		return err
	}
	return fn()
}

// AdoptWrites cancels the reservations of objects that the transaction q
// attaches to a row.
func AdoptWrites(ctx context.Context, q db.Querier, writes []ObjectRef) error {
	if err := CancelDeletions(ctx, q, writes); err != nil {
		return fmt.Errorf("adopt storage writes: %w", err)
	}
	return nil
}
