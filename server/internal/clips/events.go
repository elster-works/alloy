package clips

import (
	"context"
	"encoding/json"
	"hash/maphash"
	"log/slog"
	"sync"
	"sync/atomic"

	"github.com/zekurio/alloy/server/internal/db"
)

// QueueEvent is one delta on a user's upload-queue stream (the QueueEvent
// schema). Name is the SSE event name, equal to the JSON "type".
type QueueEvent interface {
	Name() string
	json.Marshaler
}

// QueueUpsert says a queue clip was added or changed.
type QueueUpsert struct{ Clip QueueClip }

// QueueProgress is an encode progress tick for one clip.
type QueueProgress struct {
	ID             string
	EncodeProgress int
}

// QueueRemove says a clip left the queue.
type QueueRemove struct{ ID string }

func (QueueUpsert) Name() string   { return "upsert" }
func (QueueProgress) Name() string { return "progress" }
func (QueueRemove) Name() string   { return "remove" }

func (e QueueUpsert) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Type string    `json:"type"`
		Clip QueueClip `json:"clip"`
	}{"upsert", e.Clip})
}

func (e QueueProgress) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Type           string `json:"type"`
		ID             string `json:"id"`
		EncodeProgress int    `json:"encodeProgress"`
	}{"progress", e.ID, e.EncodeProgress})
}

func (e QueueRemove) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Type string `json:"type"`
		ID   string `json:"id"`
	}{"remove", e.ID})
}

// SubscriberBuffer is how many events a subscriber may fall behind before it
// is dropped. A subscriber that cannot keep up is closed, its stream ends,
// and the client reconnects to a fresh snapshot, which the queue protocol
// already treats as authoritative. Publishers never block.
const SubscriberBuffer = 256

const hubShards = 32

// Hub fans queue events out to the open streams of each user, in process.
// Publishing is best effort: callers fire and forget, so failures are logged,
// never returned.
type Hub struct {
	q      db.Querier
	log    *slog.Logger
	seed   maphash.Seed
	shards [hubShards]hubShard
	// total counts open subscriptions, so publishers skip database reads
	// while nobody listens.
	total atomic.Int64

	// OnChange, when set, runs on every upsert or remove, subscribers or
	// not: every clip write publishes one after it commits. Set it before
	// the hub is used.
	OnChange func()
}

func (h *Hub) changed() {
	if h.OnChange != nil {
		h.OnChange()
	}
}

type hubShard struct {
	mu   sync.Mutex
	subs map[string]map[*Subscription]struct{}
}

// NewHub builds a hub that reads queue rows through q.
func NewHub(q db.Querier, log *slog.Logger) *Hub {
	h := &Hub{q: q, log: log.With("scope", "clips"), seed: maphash.MakeSeed()}
	for i := range h.shards {
		h.shards[i].subs = make(map[string]map[*Subscription]struct{})
	}
	return h
}

func (h *Hub) shard(authorID string) *hubShard {
	return &h.shards[maphash.String(h.seed, authorID)%hubShards]
}

// Subscription receives one user's queue events.
type Subscription struct {
	hub      *Hub
	authorID string
	ch       chan QueueEvent
	done     chan struct{}
}

// Subscribe opens a subscription to authorID's queue. Subscribe before
// reading the snapshot, so nothing that happens meanwhile is missed; events
// buffer until the stream drains them. Close it when the stream ends.
func (h *Hub) Subscribe(authorID string) *Subscription {
	sub := &Subscription{hub: h, authorID: authorID, ch: make(chan QueueEvent, SubscriberBuffer), done: make(chan struct{})}
	shard := h.shard(authorID)
	shard.mu.Lock()
	set := shard.subs[authorID]
	if set == nil {
		set = make(map[*Subscription]struct{})
		shard.subs[authorID] = set
	}
	set[sub] = struct{}{}
	h.total.Add(1)
	shard.mu.Unlock()
	return sub
}

// Events delivers the events in publish order. It is closed by Close, or by
// the hub when the subscriber fell SubscriberBuffer events behind.
func (s *Subscription) Events() <-chan QueueEvent { return s.ch }

// Done is closed when the subscription ends, by Close or by the hub
// dropping it. Unlike Events it can be watched by a goroutine that must not
// consume events: a stream blocked writing to its client watches Done to
// give up when the hub drops it.
func (s *Subscription) Done() <-chan struct{} { return s.done }

// Close unsubscribes. It is safe to call more than once.
func (s *Subscription) Close() {
	shard := s.hub.shard(s.authorID)
	shard.mu.Lock()
	shard.remove(s)
	shard.mu.Unlock()
}

// The shard lock protects both membership and channel sends.
func (shard *hubShard) remove(sub *Subscription) {
	set := shard.subs[sub.authorID]
	if _, open := set[sub]; !open {
		return
	}
	delete(set, sub)
	if len(set) == 0 {
		delete(shard.subs, sub.authorID)
	}
	close(sub.ch)
	close(sub.done)
	sub.hub.total.Add(-1)
}

func (h *Hub) hasSubscribers(authorID string) bool {
	if h.total.Load() == 0 {
		return false
	}
	shard := h.shard(authorID)
	shard.mu.Lock()
	n := len(shard.subs[authorID])
	shard.mu.Unlock()
	return n > 0
}

func (h *Hub) publish(authorID string, event QueueEvent) {
	if h.total.Load() == 0 {
		return
	}
	shard := h.shard(authorID)
	// Deliver each event in the same order to all of this author's streams.
	// Dropping a full subscription under the same lock closes it before the
	// next publish, even if its reader starts draining it again.
	dropped := 0
	shard.mu.Lock()
	for sub := range shard.subs[authorID] {
		select {
		case sub.ch <- event:
		default:
			shard.remove(sub)
			dropped++
		}
	}
	shard.mu.Unlock()
	for range dropped {
		h.log.Warn("queue subscriber fell behind; closing its stream", "user", authorID)
	}
}

// PublishProgress sends an encode progress tick. It reads nothing: the
// client patches the clip in place. Throttling is the caller's job.
func (h *Hub) PublishProgress(authorID, clipID string, encodeProgress int) {
	h.publish(authorID, QueueProgress{ID: clipID, EncodeProgress: encodeProgress})
}

// PublishRemove says the clip left authorID's queue.
func (h *Hub) PublishRemove(authorID, clipID string) {
	h.changed()
	h.publish(authorID, QueueRemove{ID: clipID})
}

// PublishUpsert reads the clip as the queue shows it and sends it to
// authorID's streams. When the queue no longer shows it (deleted, or
// dismissed and idle) the upsert becomes a remove.
func (h *Hub) PublishUpsert(ctx context.Context, authorID, clipID string) {
	h.changed()
	if !h.hasSubscribers(authorID) {
		return
	}
	row, err := QueueClipByID(ctx, h.q, clipID)
	if err != nil {
		h.log.Warn("publish clip upsert failed", "clip", clipID, "err", err)
		return
	}
	if row == nil {
		h.PublishRemove(authorID, clipID)
		return
	}
	h.publish(authorID, QueueUpsert{Clip: *row})
}

// PublishUpsertByID is PublishUpsert for a caller that does not know the
// author. A clip that no longer exists publishes nothing.
func (h *Hub) PublishUpsertByID(ctx context.Context, clipID string) {
	h.changed()
	if h.total.Load() == 0 {
		return
	}
	var authorID string
	err := h.q.QueryRow(ctx, `select author_id from clip where id = $1`, clipID).Scan(&authorID)
	if db.IsNoRows(err) {
		return
	}
	if err != nil {
		h.log.Warn("publish clip upsert by id failed", "clip", clipID, "err", err)
		return
	}
	h.PublishUpsert(ctx, authorID, clipID)
}
