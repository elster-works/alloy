// Package db opens the Postgres pool, applies migrations, and holds the few
// helpers every query site shares. Queries themselves are hand-written SQL
// next to the code that uses them.
package db

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// statementCacheCapacity caps the prepared statements pgx keeps per
// connection, least recently used first out.
const statementCacheCapacity = 64

// Open creates the process-wide pool and verifies the database is reachable.
//
// Every session runs in UTC. All timestamp columns are timestamptz, so stored
// instants never depend on the session time zone, but their text form does,
// and cursors and revisions built from ::text values must not change with the
// database's TimeZone setting.
func Open(ctx context.Context, databaseURL string, maxConns int) (*pgxpool.Pool, error) {
	config, err := pgxpool.ParseConfig(databaseURL)
	if err != nil {
		return nil, fmt.Errorf("parse DATABASE_URL: %w", err)
	}
	config.ConnConfig.RuntimeParams["timezone"] = "UTC"
	config.ConnConfig.ConnectTimeout = 10 * time.Second
	// Each cached statement holds a prepared statement on its connection,
	// about 260 KB of backend memory once Postgres caches its plan. Listings
	// write their page size into the SQL (a bound LIMIT changes the generic
	// plans), so every page size is its own statement; pgx's default of 512
	// would let that grow to over 100 MB per connection. The server's hot
	// statements fit in 64 with room to spare. A statement_cache_capacity
	// in DATABASE_URL still wins.
	if !setsStatementCache(databaseURL) {
		config.ConnConfig.StatementCacheCapacity = statementCacheCapacity
	}
	config.MaxConns = int32(maxConns)

	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		return nil, fmt.Errorf("open database pool: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("connect to database: %w", err)
	}
	return pool, nil
}

// setsStatementCache reports whether the connection string names
// statement_cache_capacity as a parameter. pgconn reads the string the way
// pgx does, URL or keywords with their quoting, and leaves a setting it
// does not know among the runtime parameters, where pgx picks this one up.
func setsStatementCache(databaseURL string) bool {
	config, err := pgconn.ParseConfig(databaseURL)
	if err != nil {
		return false
	}
	_, set := config.RuntimeParams["statement_cache_capacity"]
	return set
}

// Querier is the subset of pgx shared by a pool, a connection and a
// transaction. Query helpers take one so they work inside or outside a
// transaction.
type Querier interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// Collect runs a query and reads all rows, closing them even if a scan
// fails. Like pgx.CollectRows, it returns an empty slice for no matches.
func Collect[T any](ctx context.Context, q Querier, read pgx.RowToFunc[T], sql string, args ...any) ([]T, error) {
	rows, err := q.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, read)
}

// ForEach scans successive rows into the same targets, calling visit after
// each successful scan. Values that escape visit must outlive the next scan.
func ForEach(ctx context.Context, q Querier, targets []any, visit func(), sql string, args ...any) error {
	rows, err := q.Query(ctx, sql, args...)
	if err != nil {
		return err
	}
	_, err = pgx.ForEachRow(rows, targets, func() error {
		visit()
		return nil
	})
	return err
}

// Scan reads a row using the same column targets as QueryRow.
func Scan[T any](targets func(*T) []any) pgx.RowToFunc[T] {
	return func(row pgx.CollectableRow) (T, error) {
		var value T
		err := row.Scan(targets(&value)...)
		return value, err
	}
}

// NullIfEmpty maps an optional string to SQL NULL when it has no value.
func NullIfEmpty(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// CleanText makes text from outside the server storable, cut to max
// characters. Postgres rejects NUL and invalid UTF-8, and such text often
// describes a failure: if the write that records it fails too, the work is
// retried as if nothing had happened.
func CleanText(s string, max int) string {
	s = strings.ReplaceAll(strings.ToValidUTF8(s, "\uFFFD"), "\x00", "")
	count := 0
	for i := range s {
		if count == max {
			return s[:i]
		}
		count++
	}
	return s
}

// CopyString saves a wire value before pgx reuses its buffer. The builder
// only appends, so subsequent reads leave previously returned strings intact.
func CopyString(dst *strings.Builder, value []byte) string {
	if len(value) == 0 {
		return ""
	}
	start := dst.Len()
	dst.Write(value)
	return dst.String()[start:]
}

// Timestamp converts PostgreSQL microseconds since 2000-01-01. It uses
// time.Local like pgx's binary decoder. Callers handle infinity separately.
func Timestamp(micros int64) time.Time {
	const epoch = 946684800
	return time.Unix(epoch+micros/1e6, (micros%1e6)*1e3)
}

// Tx runs fn in a transaction, committing when it returns nil and rolling
// back otherwise (including on panic).
func Tx(ctx context.Context, pool *pgxpool.Pool, fn func(tx pgx.Tx) error) error {
	return pgx.BeginFunc(ctx, pool, fn)
}

// TxValue is Tx for a function that also returns a value.
func TxValue[T any](ctx context.Context, pool *pgxpool.Pool, fn func(tx pgx.Tx) (T, error)) (T, error) {
	var out T
	err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		value, err := fn(tx)
		if err != nil {
			return err
		}
		out = value
		return nil
	})
	return out, err
}

// IsNoRows reports whether err is pgx's "no rows" result.
func IsNoRows(err error) bool {
	return errors.Is(err, pgx.ErrNoRows)
}

// Postgres error codes the server branches on.
const (
	CodeUniqueViolation  = "23505"
	CodeLockNotAvailable = "55P03"
)

// ErrorCode returns the SQLSTATE of a Postgres error, or "".
func ErrorCode(err error) string {
	if pgErr, ok := errors.AsType[*pgconn.PgError](err); ok {
		return pgErr.Code
	}
	return ""
}

// IsUniqueViolation reports a unique-constraint failure. With constraint
// names given, it matches only those constraints.
func IsUniqueViolation(err error, constraints ...string) bool {
	pgErr, ok := errors.AsType[*pgconn.PgError](err)
	return ok && pgErr.Code == CodeUniqueViolation &&
		(len(constraints) == 0 || slices.Contains(constraints, pgErr.ConstraintName))
}
