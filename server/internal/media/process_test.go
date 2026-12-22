package media

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// processGone reports whether pid no longer exists (reaped, not a zombie).
func processGone(pid int) bool {
	return errors.Is(syscall.Kill(pid, 0), syscall.ESRCH)
}

// startedPID runs script under sh, which must print its pid ($$) first
// thing it is ready, and returns that pid plus the Run result channel.
func startedPID(t *testing.T, ctx context.Context, p Process, script string) (int, <-chan error) {
	t.Helper()
	pids := make(chan int, 1)
	p.Name, p.Command, p.Args = "sh", "sh", []string{"-c", script}
	p.OnStdoutLine = func(line string) {
		if pid, err := strconv.Atoi(strings.TrimSpace(line)); err == nil {
			select {
			case pids <- pid:
			default:
			}
		}
	}
	done := make(chan error, 1)
	go func() { done <- Run(ctx, p) }()
	select {
	case pid := <-pids:
		return pid, done
	case err := <-done:
		t.Fatalf("process ended before printing its pid: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("process did not start")
	}
	return 0, nil
}

func TestRunCancellationKillsChild(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	pid, done := startedPID(t, ctx, Process{Timeout: time.Minute}, "echo $$; exec sleep 30")
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v, want context.Canceled", err)
		}
		if Kind(err) != FailureNone {
			t.Fatalf("cancellation classified as %v", Kind(err))
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Run did not return after cancel")
	}
	if !processGone(pid) {
		t.Fatalf("child %d still exists after cancel", pid)
	}
}

func TestRunEscalatesToSIGKILL(t *testing.T) {
	old := killGrace
	killGrace = 300 * time.Millisecond
	defer func() { killGrace = old }()

	ctx, cancel := context.WithCancel(context.Background())
	// The shell ignores SIGTERM and stays in the foreground loop.
	pid, done := startedPID(t, ctx, Process{Timeout: time.Minute}, `trap "" TERM; echo $$; while :; do sleep 0.05; done`)
	start := time.Now()
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v", err)
		}
		if elapsed := time.Since(start); elapsed < killGrace {
			t.Fatalf("returned after %v, before the grace period", elapsed)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("SIGTERM-ignoring child was not killed")
	}
	if !processGone(pid) {
		t.Fatalf("child %d survived SIGKILL", pid)
	}
}

func TestRunTimeout(t *testing.T) {
	pid, done := startedPID(t, context.Background(), Process{Timeout: 200 * time.Millisecond}, "echo $$; exec sleep 30")
	err := <-done
	if Kind(err) != FailureTimeout {
		t.Fatalf("err = %v (kind %v), want timeout", err, Kind(err))
	}
	if !strings.Contains(err.Error(), "sh timed out") {
		t.Fatalf("message %q", err)
	}
	if !processGone(pid) {
		t.Fatalf("child %d still exists after timeout", pid)
	}
}

func TestRunExitAndStartFailures(t *testing.T) {
	tail := &tailLines{n: 2}
	err := Run(context.Background(), Process{
		Name: "sh", Command: "sh", Args: []string{"-c", "echo one >&2; echo two >&2; echo three >&2; exit 3"},
		Timeout: 5 * time.Second, OnStderrLine: tail.add, FailureDetail: tail.String,
	})
	var processErr *ProcessError
	if !errors.As(err, &processErr) || processErr.Kind != FailureExit || processErr.ExitCode != 3 {
		t.Fatalf("err = %#v", err)
	}
	if want := "sh exited with code 3\ntwo\nthree"; err.Error() != want {
		t.Fatalf("message %q, want %q", err.Error(), want)
	}

	err = Run(context.Background(), Process{Name: "nope", Command: "/nonexistent/funkbild-binary", Timeout: time.Second})
	if Kind(err) != FailureStart {
		t.Fatalf("missing binary: %v (kind %v)", err, Kind(err))
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := Run(ctx, Process{Name: "sh", Command: "sh", Args: []string{"-c", "exit 0"}, Timeout: time.Second}); !errors.Is(err, context.Canceled) {
		t.Fatalf("pre-cancelled: %v", err)
	}
	if err := Run(context.Background(), Process{Name: "true", Command: "true", Timeout: time.Second}); err != nil {
		t.Fatalf("true: %v", err)
	}
}

func TestRunLineSplittingIsBounded(t *testing.T) {
	var mu sync.Mutex
	var lines []string
	err := Run(context.Background(), Process{
		Name: "sh", Command: "sh",
		// A 40 KiB line without newline handling, then two short lines, the
		// last one unterminated.
		Args:    []string{"-c", `head -c 40960 /dev/zero | tr '\0' x; printf '\nshort\nlast'`},
		Timeout: 5 * time.Second,
		OnStdoutLine: func(line string) {
			mu.Lock()
			lines = append(lines, line)
			mu.Unlock()
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(lines) != 3 || len(lines[0]) != maxLineBytes || lines[1] != "short" || lines[2] != "last" {
		t.Fatalf("got %d lines, first %d bytes, rest %q", len(lines), len(lines[0]), lines[1:])
	}
}

func TestRunStdoutLimit(t *testing.T) {
	out := &limitedBuffer{limit: 1024}
	err := Run(context.Background(), Process{
		Name: "sh", Command: "sh", Args: []string{"-c", "head -c 1000000 /dev/zero"},
		Timeout: 5 * time.Second, Stdout: out,
	})
	if err == nil || out.buf.Len() > 1024 {
		t.Fatalf("err = %v, buffered %d", err, out.buf.Len())
	}
}
