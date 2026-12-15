package httpx

import (
	"errors"
	"io"
	"net/http"
	"os"
	"sync"
	"time"
)

// Timeouts bound how long a client may stall a request. http.Server has
// only absolute ReadTimeout and WriteTimeout, which would cut off a slow but
// honest part upload or a long download; these deadlines move with the
// bytes instead, set per connection through the response writer.
//
// The rate rules are chosen for a phone on a bad mobile link, which may
// stall for tens of seconds at a cell handover and then carry on at a few
// hundred kbit/s. A client below them costs us a goroutine, a descriptor and
// socket buffers while paying almost nothing itself, so it is cut off.
type Timeouts struct {
	// Body bounds receiving the whole request body on routes with the
	// default limit (DefaultMaxBody), counted from when the request
	// headers were read. Those bodies are JSON of a few KiB; 1 MiB in 60 s
	// is 140 kbit/s, and a 64 KiB body arrives within it at 9 kbit/s.
	Body time.Duration
	// BodyStall and BodyStep govern routes with a larger or no limit
	// (uploads): the read deadline is BodyStall after the last BodyStep
	// bytes arrived, so the client must sustain BodyStep per BodyStall on
	// average and may stall outright for up to BodyStall.
	BodyStall time.Duration
	BodyStep  int64
	// WriteStall and WriteStep govern long responses written through Copy
	// and Stream (media files, the clips archive, event streams): each
	// WriteStep bytes, or each write if smaller, must be accepted by the
	// client within WriteStall.
	WriteStall time.Duration
	WriteStep  int64
	// Response bounds writing any other response (a large JSON list to a
	// client that stopped reading), counted from when its request headers
	// were read. Zero disables it.
	Response time.Duration
}

// DefaultTimeouts are the production deadlines.
//
// Uploads must sustain 256 KiB a minute (about 35 kbit/s) and may stall for
// a minute: a 32 MiB part at 256 kbit/s takes 17 minutes and passes, where a
// fixed 300 s request timeout would demand 0.9 Mbit/s. Downloads get the
// same rule: a paused video player that stops reading is cut off after a
// minute and resumes with a Range request, as browsers do. Response is the
// backstop for responses that do not roll their own deadline: far above any
// handler's running time (a reverse proxy's default read timeout is 60 s),
// and enough for a 3 MiB static asset at 40 kbit/s (internal/web still
// copies files without a rolling deadline).
var DefaultTimeouts = Timeouts{
	Body:       60 * time.Second,
	BodyStall:  60 * time.Second,
	BodyStep:   256 << 10,
	WriteStall: 60 * time.Second,
	WriteStep:  256 << 10,
	Response:   10 * time.Minute,
}

// connDeadlines is what net/http's response writer offers to move the
// connection's deadlines (http.ResponseController uses the same methods).
type connDeadlines interface {
	SetReadDeadline(time.Time) error
	SetWriteDeadline(time.Time) error
}

// pastDeadline fails any pending and later I/O at once. The zero time would
// mean no deadline.
var pastDeadline = time.Unix(1, 0)

// deadlineBody wraps the request body and moves the connection's read
// deadline as it is read. Observe embeds one in the per-request state.
type deadlineBody struct {
	io.ReadCloser
	conn     connDeadlines
	timeouts *Timeouts
	// stream selects the progress rule; otherwise the fixed Body deadline
	// set by Observe stands.
	stream bool
	// pending counts the bytes since the deadline last moved.
	pending int64
	// done is set once the body ended or timed out; the deadline is then
	// left alone.
	done     bool
	timedOut bool
}

func (b *deadlineBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if b.done {
		return n, err
	}
	switch {
	case err == nil:
		if b.stream {
			b.pending += int64(n)
			if b.pending >= b.timeouts.BodyStep {
				b.pending = 0
				b.extend(time.Now())
			}
		}
	case err == io.EOF:
		// Clear the deadline: once the body is read, net/http watches the
		// connection for a hang-up in the background, and a read deadline
		// firing there would cancel the request's context while the
		// handler is still working.
		b.done = true
		b.conn.SetReadDeadline(time.Time{}) //nolint:errcheck // a closed connection fails later anyway
		if b.stream {
			b.extendWrite(time.Now())
		}
	case errors.Is(err, os.ErrDeadlineExceeded):
		b.done = true
		b.timedOut = true
	}
	return n, err
}

// startStream switches the body to the progress rule, from now.
func (b *deadlineBody) startStream() {
	if b.conn == nil || b.done {
		return
	}
	b.stream = true
	b.extend(time.Now())
}

func (b *deadlineBody) extend(now time.Time) {
	b.conn.SetReadDeadline(now.Add(b.timeouts.BodyStall)) //nolint:errcheck
	b.extendWrite(now)
}

// extendWrite keeps the Response backstop from expiring under a long
// upload before its answer is written.
func (b *deadlineBody) extendWrite(now time.Time) {
	if b.timeouts.Response > 0 {
		b.conn.SetWriteDeadline(now.Add(b.timeouts.Response)) //nolint:errcheck
	}
}

// BodyTimedOut reports whether reading the request body hit its deadline.
// The body's own error says so too, but code between it and the handler
// (a JSON decoder, a copy) may replace that error with its own.
func BodyTimedOut(r *http.Request) bool {
	req := requestFrom(r.Context())
	return req != nil && req.body.timedOut
}

// IsTimeout reports whether err is a connection deadline firing.
func IsTimeout(err error) bool { return errors.Is(err, os.ErrDeadlineExceeded) }

func timeoutsOf(req *request) *Timeouts {
	if req != nil && req.timeouts != nil {
		return req.timeouts
	}
	return &DefaultTimeouts
}

// Copy writes n bytes of src to w (all of src when n < 0) under the rolling
// write deadline: the client must accept each WriteStep bytes within
// WriteStall. It copies in WriteStep pieces through io.Copy, so a file
// still reaches the connection's sendfile path; the deadline moves between
// pieces. It returns io.ErrUnexpectedEOF when src ends before n bytes.
//
// The deadline stays set when Copy returns, bounding net/http's final
// flush, which clears it afterwards for the next request on the connection.
func Copy(w http.ResponseWriter, r *http.Request, src io.Reader, n int64) (int64, error) {
	req := requestFrom(r.Context())
	if req == nil || req.conn == nil {
		if n < 0 {
			return io.Copy(w, src)
		}
		return copyN(w, src, n)
	}
	t := timeoutsOf(req)
	step := t.WriteStep
	if step <= 0 {
		step = 1 << 62
	}
	// One LimitedReader reused for every piece: TCPConn.ReadFrom recognises
	// it around an *os.File and sends with sendfile.
	limited := &io.LimitedReader{R: src}
	// Throttle netpoll timer mutations: moving the deadline at most once per
	// quarter-stall (capped at 5s) preserves stall protection without mutating
	// timers on every 256 KiB chunk of a fast transfer.
	refreshEvery := min(t.WriteStall/4, 5*time.Second)
	var lastDeadline time.Time
	var written int64
	for n < 0 || written < n {
		piece := step
		if n >= 0 {
			piece = min(piece, n-written)
		}
		now := time.Now()
		if lastDeadline.IsZero() || now.Sub(lastDeadline) >= refreshEvery {
			req.conn.SetWriteDeadline(now.Add(t.WriteStall)) //nolint:errcheck
			lastDeadline = now
		}
		limited.N = piece
		copied, err := io.Copy(w, limited)
		written += copied
		if err != nil {
			return written, err
		}
		if copied < piece {
			if n < 0 {
				return written, nil
			}
			return written, io.ErrUnexpectedEOF
		}
	}
	return written, nil
}

func copyN(w io.Writer, src io.Reader, n int64) (int64, error) {
	copied, err := io.CopyN(w, src, n)
	if err == io.EOF {
		err = io.ErrUnexpectedEOF
	}
	return copied, err
}

// ErrStreamStopped is returned by a Stream's writes after Stop.
var ErrStreamStopped = errors.New("httpx: stream stopped")

// Stream writes a long response under the rolling write deadline: before
// every write the client gets WriteStall more to accept it. Stop, from any
// goroutine, ends a write blocked on a client that stopped reading.
type Stream struct {
	w     http.ResponseWriter
	rc    *http.ResponseController
	conn  connDeadlines
	stall time.Duration

	// mu orders writes against Stop, so Stop's past deadline is never
	// replaced by a later one while the write it is meant for is blocked.
	mu           sync.Mutex
	writing      bool
	stopped      bool
	lastDeadline time.Time
}

// NewStream wraps w for the request r.
func NewStream(w http.ResponseWriter, r *http.Request) *Stream {
	req := requestFrom(r.Context())
	s := &Stream{w: w, rc: http.NewResponseController(w), stall: timeoutsOf(req).WriteStall}
	if req != nil {
		s.conn = req.conn
	}
	return s
}

// begin moves the deadline for the next write, unless the stream stopped.
func (s *Stream) begin() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stopped {
		return ErrStreamStopped
	}
	s.writing = true
	if s.conn != nil {
		now := time.Now()
		refreshEvery := min(s.stall/4, 5*time.Second)
		if s.lastDeadline.IsZero() || now.Sub(s.lastDeadline) >= refreshEvery {
			s.conn.SetWriteDeadline(now.Add(s.stall)) //nolint:errcheck
			s.lastDeadline = now
		}
	}
	return nil
}

// end closes the write begin opened. Stop may arrive after that write has
// returned but before end runs; its past deadline then has nothing to
// interrupt and would instead fail the chunk net/http writes to end the
// response, so the client would see a cut-off stream. A write that
// succeeded puts a live deadline back.
func (s *Stream) end(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.writing = false
	if s.stopped && err == nil && s.conn != nil {
		s.conn.SetWriteDeadline(time.Now().Add(s.stall)) //nolint:errcheck
	}
}

// Write writes p to the response.
func (s *Stream) Write(p []byte) (n int, err error) {
	if err := s.begin(); err != nil {
		return 0, err
	}
	defer func() { s.end(err) }()
	return s.w.Write(p)
}

// WriteFlush writes p and flushes it to the client, as one deadline.
func (s *Stream) WriteFlush(p []byte) (err error) {
	if err := s.begin(); err != nil {
		return err
	}
	defer func() { s.end(err) }()
	if _, err := s.w.Write(p); err != nil {
		return err
	}
	return s.rc.Flush()
}

// Stop fails every later write and, if one is in progress, that one at
// once; the response is then cut short and net/http drops the connection.
// Between writes it only marks the stream, so a handler that returns
// promptly still ends its response cleanly. Call it only while the handler
// is running.
func (s *Stream) Stop() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stopped {
		return
	}
	s.stopped = true
	if s.writing && s.conn != nil {
		s.conn.SetWriteDeadline(pastDeadline) //nolint:errcheck
	}
}
