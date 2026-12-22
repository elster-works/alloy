package server

import (
	"context"
	"fmt"
	"os"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/elster-works/funkbild/server/internal/env"
)

// Startup recovery assumes exclusive access to both the work queues and
// their files. Hold the database session and directory descriptors until
// the last worker has stopped, even when startup fails partway through.
type ownership struct {
	conn  *pgx.Conn
	roots []*os.File
	stop  context.CancelFunc
	lost  chan error
}

func acquire(ctx context.Context, e *env.Env) (*ownership, error) {
	// Parse the same URL as the main pool, including its pool-only options.
	config, err := pgxpool.ParseConfig(e.DatabaseURL)
	if err != nil {
		return nil, fmt.Errorf("parse DATABASE_URL: %w", err)
	}
	config.ConnConfig.ConnectTimeout = 10 * time.Second
	conn, err := pgx.ConnectConfig(ctx, config.ConnConfig)
	if err != nil {
		return nil, fmt.Errorf("connect for ownership: %w", err)
	}
	o := &ownership{conn: conn}
	var ok bool
	if err := conn.QueryRow(ctx, `select pg_try_advisory_lock(hashtext('funkbild_server'))`).Scan(&ok); err != nil {
		o.close()
		return nil, fmt.Errorf("lock database: %w", err)
	}
	if !ok {
		o.close()
		return nil, fmt.Errorf("another Funkbild server owns the database")
	}
	for _, path := range []string{e.Storage.ClipsPath, e.Storage.ThumbnailsPath, e.Storage.AssetsPath} {
		if err := o.lockRoot(path); err != nil {
			o.close()
			return nil, fmt.Errorf("lock storage root %q: %w", path, err)
		}
	}
	return o, nil
}

func (o *ownership) lockRoot(path string) error {
	if err := os.MkdirAll(path, 0750); err != nil {
		return err
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	o.roots = append(o.roots, f)
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		if err == syscall.EWOULDBLOCK {
			return fmt.Errorf("already in use by Funkbild")
		}
		return err
	}
	return nil
}

// Wait for disconnects between pings. A silent network failure can leave
// an idle socket open, so each ping also has its own deadline. Only this
// goroutine uses the lock connection until shutdown.
func (o *ownership) watch(interval time.Duration) {
	ctx, cancel := context.WithCancel(context.Background())
	o.stop = cancel
	o.lost = make(chan error, 1)
	go func() {
		defer close(o.lost)
		for ctx.Err() == nil {
			wait, cancelWait := context.WithTimeout(ctx, interval)
			_, err := o.conn.WaitForNotification(wait)
			cancelWait()
			if pgconn.Timeout(err) {
				ping, cancelPing := context.WithTimeout(ctx, 5*time.Second)
				err = o.conn.Ping(ping)
				cancelPing()
			}
			if err != nil && ctx.Err() == nil {
				o.lost <- fmt.Errorf("lost database ownership: %w", err)
				return
			}
		}
	}()
}

func (o *ownership) close() {
	if o.stop != nil {
		o.stop()
		<-o.lost
	}
	for _, f := range o.roots {
		f.Close()
	}
	o.conn.Close(context.Background())
}
