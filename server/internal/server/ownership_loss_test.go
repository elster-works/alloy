package server

import (
	"net"
	"strings"
	"testing"
	"time"

	"github.com/zekurio/alloy/server/internal/logx"
	"github.com/zekurio/alloy/server/internal/testutil"
)

func TestLostDatabaseOwnership(t *testing.T) {
	ctx := t.Context()
	app, err := New(ctx, testutil.Env(t, testutil.DatabaseURL(t), nil), logx.Discard())
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	pid := app.owner.conn.PgConn().PID()
	if err := app.Start(ctx); err != nil {
		t.Fatal(err)
	}

	// Terminate only this test's lock session, leaving the query pool healthy.
	var killed bool
	if err := app.DB.QueryRow(ctx, "select pg_terminate_backend($1)", int32(pid)).Scan(&killed); err != nil || !killed {
		t.Fatalf("terminate owner: %v", err)
	}
	select {
	case err := <-app.owner.lost:
		if err == nil || !strings.Contains(err.Error(), "lost database ownership") {
			t.Fatalf("unexpected error: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("lost lock went undetected")
	}
}

func TestOwnershipPingsIdleConnection(t *testing.T) {
	ctx := t.Context()
	app, err := New(ctx, testutil.Env(t, testutil.DatabaseURL(t), nil), logx.Discard())
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	pid := int32(app.owner.conn.PgConn().PID())
	// Observe the lock backend through another session. Two successive queries
	// after migration demonstrate that an idle wait timeout is recoverable.
	lastQuery := func() time.Time {
		t.Helper()
		var stamp time.Time
		if err := app.DB.QueryRow(ctx, "select query_start from pg_stat_activity where pid = $1", pid).Scan(&stamp); err != nil {
			t.Fatal(err)
		}
		return stamp
	}
	prev := lastQuery()
	app.owner.watch(25 * time.Millisecond)
	timeout := time.After(5 * time.Second)
	for pings := 0; pings < 2; {
		select {
		case err := <-app.owner.lost:
			t.Fatalf("idle lock lost: %v", err)
		case <-timeout:
			t.Fatalf("observed only %d ownership pings", pings)
		case <-time.After(10 * time.Millisecond):
			if stamp := lastQuery(); stamp.After(prev) {
				pings++
				prev = stamp
			}
		}
	}
}

func TestOccupiedPortPreventsWorkerStartup(t *testing.T) {
	listener, err := net.Listen("tcp", ":0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	ctx := t.Context()
	e := testutil.Env(t, testutil.DatabaseURL(t), nil)
	e.Port = listener.Addr().(*net.TCPAddr).Port
	app, err := New(ctx, e, logx.Discard())
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	if err := app.Run(ctx); err == nil || !strings.Contains(err.Error(), "listen on port") {
		t.Fatalf("expected bind failure, got %v", err)
	}
	if app.started || app.owner.stop != nil {
		t.Fatal("started workers before binding the port")
	}
}
