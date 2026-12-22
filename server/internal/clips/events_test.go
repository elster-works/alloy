package clips

import (
	"context"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/elster-works/funkbild/server/internal/logx"
	"github.com/elster-works/funkbild/server/internal/testutil"
)

func TestHubConcurrentPublishers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		hub := NewHub(nil, logx.Discard())
		const publishers, perPublisher = 8, 400
		// A stalled subscriber must not block other readers or publishers.
		stalled := hub.Subscribe("alice")
		bob := hub.Subscribe("bob")
		defer bob.Close()

		var wg sync.WaitGroup
		var streams [3][publishers * perPublisher]QueueProgress
		for i := range streams {
			sub := hub.Subscribe("alice")
			wg.Go(func() {
				defer sub.Close()
				for n := range streams[i] {
					msg, ok := <-sub.Events()
					if !ok {
						t.Errorf("healthy reader %d dropped at event %d", i, n)
						return
					}
					streams[i][n] = msg.(QueueProgress)
				}
			})
		}
		for p := range publishers {
			wg.Go(func() {
				for n := 0; n < perPublisher; n++ {
					hub.PublishProgress("alice", string(rune('a'+p)), n)
					if n%10 == 0 {
						time.Sleep(time.Millisecond) // let healthy readers drain before the next batch
					}
				}
			})
		}
		wg.Wait()

		if streams[0] != streams[1] || streams[0] != streams[2] {
			t.Fatal("readers received events in different orders")
		}
		next := make(map[string]int, publishers)
		for _, e := range streams[0] {
			if e.EncodeProgress != next[e.ID] {
				t.Fatalf("publisher %s sent %d, want %d", e.ID, e.EncodeProgress, next[e.ID])
			}
			next[e.ID]++
		}
		if len(next) != publishers {
			t.Fatalf("publisher counts %v", next)
		}

		select {
		case <-stalled.Done():
		default:
			t.Fatal("stalled reader still subscribed")
		}
		if n := len(stalled.Events()); n != SubscriberBuffer {
			t.Fatalf("stalled reader buffered %d events", n)
		}
		// Draining must terminate. Closing an already dropped reader is safe.
		for range stalled.Events() {
		}
		stalled.Close()
		stalled.Close()

		select {
		case e := <-bob.Events():
			t.Fatalf("bob received alice's event %v", e)
		default:
		}
		hub.PublishRemove("alice", "x") // nobody left; must not panic
		if n := hub.total.Load(); n != 1 {
			t.Fatalf("total = %d, want 1", n)
		}
	})
}

func TestHubPublishUpsert(t *testing.T) {
	pool := testutil.DB(t)
	ctx := context.Background()
	counter := &testutil.CountingQuerier{Querier: pool}
	hub := NewHub(counter, logx.Discard())
	author := testutil.CreateUser(t, pool, testutil.UserOptions{})
	active := insertClip(t, pool, seedClip{Author: author.ID, Title: "active", Status: StatusProcessing})
	dismissedIdle := insertClip(t, pool, seedClip{Author: author.ID, Title: "idle", Dismissed: true})

	// Nobody listens: no database reads.
	hub.PublishUpsert(ctx, author.ID, active)
	hub.PublishUpsertByID(ctx, active)
	if n := counter.Count.Load(); n != 0 {
		t.Fatalf("publishing without subscribers ran %d queries", n)
	}

	sub := hub.Subscribe(author.ID)
	defer sub.Close()
	other := hub.Subscribe("00000000-0000-4000-8000-000000000001")
	defer other.Close()

	next := func() QueueEvent {
		t.Helper()
		select {
		case e := <-sub.Events():
			return e
		case <-time.After(5 * time.Second):
			t.Fatal("no event")
			return nil
		}
	}

	hub.PublishUpsert(ctx, author.ID, active)
	if e, ok := next().(QueueUpsert); !ok || e.Clip.ID != active || e.Clip.Status != StatusProcessing {
		t.Fatalf("upsert = %#v", e)
	}
	// A dismissed, idle clip has left the queue: the upsert becomes a remove.
	hub.PublishUpsert(ctx, author.ID, dismissedIdle)
	if e, ok := next().(QueueRemove); !ok || e.ID != dismissedIdle {
		t.Fatalf("dismissed upsert = %#v", e)
	}
	hub.PublishUpsertByID(ctx, active)
	if e, ok := next().(QueueUpsert); !ok || e.Clip.ID != active {
		t.Fatalf("upsert by id = %#v", e)
	}
	// A deleted clip publishes nothing by id.
	hub.PublishUpsertByID(ctx, "00000000-0000-4000-8000-0000000000ff")
	hub.PublishProgress(author.ID, active, 99)
	if e, ok := next().(QueueProgress); !ok || e.EncodeProgress != 99 {
		t.Fatalf("progress = %#v", e)
	}
	select {
	case e := <-other.Events():
		t.Fatalf("other user received %#v", e)
	default:
	}
}
