package clipsapi

import (
	"encoding/json"
	"net/http"
	"time"

	"github.com/elster-works/funkbild/server/internal/auth"
	"github.com/elster-works/funkbild/server/internal/clips"
	"github.com/elster-works/funkbild/server/internal/httpx"
)

// MaxEventStreamsPerUser caps one account's open event streams. The web app
// holds one per tab; 16 leaves room for several tabs on each of a few
// devices (over HTTP/1.1 a browser opens at most six connections to a host,
// so one browser profile alone stays well under it).
const MaxEventStreamsPerUser = 16

// eventStreamRetryAfterSec is the Retry-After over the cap. A slot frees
// when another stream ends: at once for a closed tab, within the write
// stall timeout for a client that stopped reading.
const eventStreamRetryAfterSec = 30

var (
	sseRetryLine   = []byte("retry: 3000\n")
	heartbeatEvent = []byte("event: heartbeat\ndata: \n\n")
)

// streamClipQueueEvents is the Server-Sent Events stream of the caller's
// upload queue: a snapshot, then the hub's events as they happen, with a
// heartbeat after every quiet interval.
//
// The stream holds no database connection while it waits: the snapshot and
// each session check borrow one from the pool briefly. It ends on client
// disconnect, server shutdown, a caller the route would no longer admit, a
// failed session check, a write error, or a subscription the hub dropped for
// falling behind. Every case leaves the client to reconnect and take the
// next snapshot as authoritative.
//
// Every write runs under the rolling write deadline (httpx.Stream), so a
// client that stops reading is cut off once its socket buffers fill and
// the deadline passes. Disconnect, shutdown and a dropped subscription also
// end a write already blocked, instead of waiting for that deadline.
func (a *API) streamClipQueueEvents(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	if r.Method == http.MethodHead {
		startEventStream(w)
		return nil
	}
	userID := auth.ViewerID(r)

	// Subscribe before reading the snapshot, so events that happen while it
	// is read are held and sent after it rather than lost.
	sub := a.Hub.Subscribe(userID)
	defer sub.Close()
	snapshot, err := clips.QueueSnapshot(ctx, a.Pool, userID)
	if err != nil {
		return err
	}

	startEventStream(w)
	stream := sseWriter{httpx.NewStream(w, r)}
	// The loop below notices these signals only between writes.
	stopWatching := make(chan struct{})
	watcherDone := make(chan struct{})
	go func() {
		defer close(watcherDone)
		select {
		case <-ctx.Done():
		case <-a.Shutdown:
		case <-sub.Done():
		case <-stopWatching:
			return
		}
		stream.Stop()
	}()
	// Stop must never run after the handler returned: the connection may
	// already carry the next request. Wait for the watcher before leaving.
	defer func() {
		close(stopWatching)
		<-watcherDone
	}()

	if err := stream.WriteFlush(sseRetryLine); err != nil {
		return nil
	}
	if err := stream.event("snapshot", snapshot); err != nil {
		return nil
	}
	snapshot = nil

	timer := time.NewTimer(a.Heartbeat)
	defer timer.Stop()
	// The stream authenticates only when it opens. Apply the route's rule
	// again once per interval, busy or idle, so a caller who could no longer
	// read the snapshot stops receiving events; the reconnect then gets a 401
	// or 403.
	checkedAt := time.Now()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-a.Shutdown:
			return nil
		case event, ok := <-sub.Events():
			if !ok {
				return nil
			}
			if err := stream.event(event.Name(), event); err != nil {
				return nil
			}
			timer.Reset(a.Heartbeat)
		case <-timer.C:
			if err := stream.WriteFlush(heartbeatEvent); err != nil {
				return nil
			}
			timer.Reset(a.Heartbeat)
		}
		if time.Since(checkedAt) < a.Heartbeat {
			continue
		}
		checkedAt = time.Now()
		allowed, err := a.Sessions.StillAllowed(r)
		if err != nil {
			// Ending is safe: the reconnect authenticates from scratch.
			if ctx.Err() == nil {
				a.Log.WarnContext(ctx, "event stream session check failed", "err", err)
			}
			return nil
		}
		if !allowed {
			return nil
		}
	}
}

func startEventStream(w http.ResponseWriter) {
	header := w.Header()
	header.Set("Content-Type", "text/event-stream")
	header.Set("Cache-Control", "no-cache, no-transform")
	header.Set("X-Accel-Buffering", "no")
	header.Set("Content-Encoding", "identity")
	w.WriteHeader(http.StatusOK)
}

// sseWriter frames and flushes events. Each message is one event line and
// one data line; JSON never contains a raw newline.
type sseWriter struct{ *httpx.Stream }

func (s sseWriter) event(name string, payload any) error {
	data, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	buf := make([]byte, 0, len("event: \ndata: \n\n")+len(name)+len(data))
	buf = append(buf, "event: "...)
	buf = append(buf, name...)
	buf = append(buf, "\ndata: "...)
	buf = append(buf, data...)
	buf = append(buf, "\n\n"...)
	return s.WriteFlush(buf)
}
