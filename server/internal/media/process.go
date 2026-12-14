package media

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"
)

// KillGrace is the pause between SIGTERM and SIGKILL when stopping a process
// that was cancelled or timed out, so one that ignores SIGTERM cannot hold
// its caller forever.
const KillGrace = 5 * time.Second

// killGrace is KillGrace; tests shorten it.
var killGrace = KillGrace

// FailureKind says why a process run failed: it never started, it ran out of
// time, or it exited with an error. Only an exit is about the input itself,
// so callers that try several inputs in turn, like the poster candidates,
// move on after an exit and stop on the other two.
type FailureKind string

const (
	// FailureNone means the error did not come from a process run.
	FailureNone    FailureKind = ""
	FailureStart   FailureKind = "start"
	FailureTimeout FailureKind = "timeout"
	FailureExit    FailureKind = "exit"
)

func (k FailureKind) String() string { return cmp.Or(string(k), "none") }

// ProcessError is a failed process run other than cancellation.
type ProcessError struct {
	Kind FailureKind
	// ExitCode is the exit status, or -1 when the process did not exit
	// normally (never started, or killed by a signal).
	ExitCode int
	msg      string
	detail   string
	cause    error
}

func (e *ProcessError) Error() string {
	if e.detail == "" {
		return e.msg
	}
	return e.msg + "\n" + e.detail
}

func (e *ProcessError) Unwrap() error { return e.cause }

// Kind classifies err; FailureNone when it is not a *ProcessError.
func Kind(err error) FailureKind {
	var processErr *ProcessError
	if errors.As(err, &processErr) {
		return processErr.Kind
	}
	return FailureNone
}

// Process describes one child process run.
type Process struct {
	// Name is used in error messages, e.g. "ffmpeg".
	Name    string
	Command string
	Args    []string
	Timeout time.Duration
	Dir     string
	// Priority is a best-effort niceness for the child; zero keeps the
	// server's own.
	Priority int
	// Stdin feeds the child's standard input; nil gives it /dev/null.
	Stdin io.Reader
	// Stdout receives raw standard output. When OnStdoutLine is also set,
	// OnStdoutLine wins. With neither, stdout is discarded.
	Stdout io.Writer
	// OnStdoutLine and OnStderrLine receive output line by line, without
	// the newline. Lines longer than maxLineBytes are truncated. Without a
	// callback the stream is discarded.
	OnStdoutLine func(line string)
	OnStderrLine func(line string)
	// FailureDetail is appended to a failure's message, such as a stderr
	// tail. It runs after the process has exited and its output drained.
	FailureDetail func() string
}

// maxLineBytes bounds one buffered output line, so a child that writes
// without newlines cannot grow the server's memory.
const maxLineBytes = 16 * 1024

// Run runs p to completion. It returns nil on exit code 0 and the context's
// error when ctx ends first; any other failure is a *ProcessError that Kind
// classifies. On cancellation or timeout the child gets SIGTERM, then
// SIGKILL after KillGrace. The child is always waited for, so no path leaves
// a zombie.
//
// The child inherits the server's environment unchanged.
func Run(ctx context.Context, p Process) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	runCtx, cancel := context.WithTimeoutCause(ctx, p.Timeout, errProcessTimeout)
	defer cancel()

	cmd := exec.CommandContext(runCtx, p.Command, p.Args...)
	cmd.Dir = p.Dir
	cmd.Stdin = p.Stdin
	cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
	// After the context ends, Wait gives the child KillGrace to exit before
	// it sends SIGKILL and closes the pipes.
	cmd.WaitDelay = killGrace

	stdoutLines := newLineWriter(p.OnStdoutLine)
	stderrLines := newLineWriter(p.OnStderrLine)
	switch {
	case stdoutLines != nil:
		cmd.Stdout = stdoutLines
	case p.Stdout != nil:
		cmd.Stdout = p.Stdout
	}
	if stderrLines != nil {
		cmd.Stderr = stderrLines
	}

	fail := func(kind FailureKind, exitCode int, cause error, format string, args ...any) error {
		detail := ""
		if p.FailureDetail != nil {
			detail = p.FailureDetail()
		}
		return &ProcessError{Kind: kind, ExitCode: exitCode, msg: fmt.Sprintf(format, args...), detail: detail, cause: cause}
	}

	if err := cmd.Start(); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fail(FailureStart, -1, err, "Failed to start %s (%s): %v", p.Name, p.Command, err)
	}
	if p.Priority != 0 {
		// Unsupported platforms and already-exited processes keep the
		// default.
		_ = setPriority(cmd.Process.Pid, p.Priority)
	}

	waitErr := cmd.Wait()
	stdoutLines.flush()
	stderrLines.flush()

	if ctx.Err() != nil {
		return ctx.Err()
	}
	exitCode := -1
	if cmd.ProcessState != nil {
		exitCode = cmd.ProcessState.ExitCode()
	}
	if errors.Is(context.Cause(runCtx), errProcessTimeout) {
		return fail(FailureTimeout, exitCode, waitErr, "%s timed out after %ds", p.Name, int(p.Timeout.Round(time.Second)/time.Second))
	}
	if waitErr != nil {
		var exitErr *exec.ExitError
		if !errors.As(waitErr, &exitErr) && !errors.Is(waitErr, exec.ErrWaitDelay) {
			// The output copy failed, e.g. a caller's writer refused bytes.
			return fail(FailureExit, exitCode, waitErr, "%s output failed: %v", p.Name, waitErr)
		}
		if exitCode != 0 {
			return fail(FailureExit, exitCode, waitErr, "%s exited with code %d", p.Name, exitCode)
		}
	}
	return nil
}

var errProcessTimeout = errors.New("process timed out")

// lineWriter splits a byte stream into lines for a callback.
type lineWriter struct {
	onLine func(string)
	buf    []byte
}

func newLineWriter(onLine func(string)) *lineWriter {
	if onLine == nil {
		return nil
	}
	return &lineWriter{onLine: onLine}
}

func (w *lineWriter) Write(p []byte) (int, error) {
	n := len(p)
	for len(p) > 0 {
		i := bytes.IndexByte(p, '\n')
		chunk := p
		if i >= 0 {
			chunk = p[:i]
		}
		if room := maxLineBytes - len(w.buf); room > 0 {
			w.buf = append(w.buf, chunk[:min(room, len(chunk))]...)
		}
		if i < 0 {
			break
		}
		w.emit()
		p = p[i+1:]
	}
	return n, nil
}

func (w *lineWriter) emit() {
	w.onLine(string(w.buf))
	w.buf = w.buf[:0]
}

// flush emits a final line that had no newline.
func (w *lineWriter) flush() {
	if w != nil && len(w.buf) > 0 {
		w.emit()
	}
}

// limitedBuffer collects output up to a byte cap and fails beyond it, which
// stops the child once the pipe backs up.
type limitedBuffer struct {
	buf   bytes.Buffer
	limit int
}

var errOutputTooLarge = errors.New("output exceeds its size limit")

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if b.buf.Len()+len(p) > b.limit {
		return 0, errOutputTooLarge
	}
	return b.buf.Write(p)
}

// tailLines keeps the last n non-blank lines of a stream.
type tailLines struct {
	lines []string
	n     int
}

func (t *tailLines) add(line string) {
	if strings.TrimSpace(line) == "" {
		return
	}
	if len(t.lines) == t.n {
		copy(t.lines, t.lines[1:])
		t.lines = t.lines[:t.n-1]
	}
	t.lines = append(t.lines, line)
}

func (t *tailLines) String() string { return strings.Join(t.lines, "\n") }

func fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}
