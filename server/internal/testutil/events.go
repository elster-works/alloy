package testutil

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

// Event retains the original frame for tests of the wire format.
type Event struct {
	Name, Data, Raw string
}

// EventStream reads server-sent events in the background. A single test
// goroutine consumes them and keeps a short description of each for failures.
type EventStream struct {
	Response *http.Response
	cancel   context.CancelFunc
	events   chan Event
	done     chan struct{}
	err      error
	history  strings.Builder
}

func (c *Client) OpenStream(t testing.TB, path string) *EventStream {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.BaseURL+path, nil)
	NoError(t, err)
	req.Header = c.Header.Clone()
	req.Header.Set("Accept", "text/event-stream")
	res, err := c.HTTP.Do(req)
	NoError(t, err)
	if res.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(res.Body)
		res.Body.Close()
		t.Fatalf("open %s: status %d: %s", path, res.StatusCode, body)
	}
	s := &EventStream{Response: res, cancel: cancel, events: make(chan Event, 1024), done: make(chan struct{})}
	go func() {
		defer close(s.done)
		defer close(s.events)
		defer res.Body.Close()
		s.err = s.read(ctx)
	}()
	t.Cleanup(s.Close)
	return s
}

func (s *EventStream) read(ctx context.Context) error {
	r := bufio.NewReader(s.Response.Body)
	var ev Event
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return err
		}
		ev.Raw += line
		switch {
		case line == "\n":
			select {
			case s.events <- ev:
				ev = Event{}
			case <-ctx.Done():
				return ctx.Err()
			}
		case strings.HasPrefix(line, "retry: "):
			// Standard SSE reconnection directive; does not dispatch an event.
		case strings.HasPrefix(line, "event: "):
			ev.Name = strings.TrimSuffix(strings.TrimPrefix(line, "event: "), "\n")
		case strings.HasPrefix(line, "data:"):
			ev.Data += strings.TrimSuffix(strings.TrimPrefix(strings.TrimPrefix(line, "data:"), " "), "\n")
		default:
			return fmt.Errorf("unexpected stream line %q", line)
		}
	}
}

func (s *EventStream) Close() {
	s.cancel()
	<-s.done
}

func (s *EventStream) History() string { return s.history.String() }

func (s *EventStream) Next(t testing.TB, timeout time.Duration) Event {
	t.Helper()
	return s.WaitFor(t, timeout, "an event", nil)
}

// WaitFor consumes events until one matches, under a single deadline.
func (s *EventStream) WaitFor(t testing.TB, timeout time.Duration, what string, match func(Event) bool) Event {
	t.Helper()
	deadline := time.After(timeout)
	for {
		select {
		case ev, ok := <-s.events:
			if !ok {
				t.Fatalf("stream ended while waiting for %s: %v; events: %s", what, s.err, s.History())
			}
			fmt.Fprintf(&s.history, "\n  %s: %.160s", ev.Name, ev.Data)
			if match == nil || match(ev) {
				return ev
			}
		case <-deadline:
			t.Fatalf("timed out after %s waiting for %s; events: %s", timeout, what, s.History())
		}
	}
}

// ExpectEnd requires a clean server-side close, independent of buffered events.
func (s *EventStream) ExpectEnd(t testing.TB, timeout time.Duration) {
	t.Helper()
	select {
	case <-s.done:
		if s.err != io.EOF {
			t.Fatalf("stream ended with %v, want EOF", s.err)
		}
	case <-time.After(timeout):
		t.Fatalf("stream did not end within %s", timeout)
	}
}
