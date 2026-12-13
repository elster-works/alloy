package db

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io/fs"
	"strings"

	"github.com/jackc/pgx/v5"
)

// Migrate applies numbered SQL files in order, in one transaction. The
// recorded history must be an exact prefix of the files in this build.
func Migrate(ctx context.Context, conn *pgx.Conn, files fs.FS) ([]string, error) {
	names, err := fs.Glob(files, "*.sql")
	if err != nil {
		return nil, err
	}
	if len(names) == 0 {
		return nil, fmt.Errorf("no SQL migrations found")
	}
	var applied []string
	err = pgx.BeginFunc(ctx, conn, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `select pg_advisory_xact_lock(hashtext('alloy_migrations'))`); err != nil {
			return fmt.Errorf("lock migrations: %w", err)
		}
		if _, err := tx.Exec(ctx, `set local timezone = 'UTC'; set local search_path = public`); err != nil {
			return err
		}
		var old bool
		if err := tx.QueryRow(ctx, `select to_regclass('drizzle.__drizzle_migrations') is not null
			or (to_regclass('public.clip') is not null and to_regclass('public.alloy_migration') is null)`).Scan(&old); err != nil {
			return fmt.Errorf("check database version: %w", err)
		}
		if old {
			return fmt.Errorf("pre-1.0 Alloy database detected: start with a fresh database and storage directories")
		}
		if _, err := tx.Exec(ctx, `create table if not exists public.alloy_migration (
			name text primary key,
			sha256 text not null,
			applied_at timestamptz not null default now()
		)`); err != nil {
			return fmt.Errorf("prepare migrations: %w", err)
		}
		rows, err := tx.Query(ctx, "select name, sha256 from public.alloy_migration order by name")
		if err != nil {
			return err
		}
		type record struct{ Name, Hash string }
		history, err := pgx.CollectRows(rows, pgx.RowToStructByPos[record])
		if err != nil {
			return err
		}
		if len(history) > len(names) {
			return fmt.Errorf("database has newer migrations than this server")
		}
		for i, name := range names {
			if !strings.HasPrefix(name, fmt.Sprintf("%04d_", i+1)) {
				return fmt.Errorf("expected migration %04d, found %s", i+1, name)
			}
			sql, err := fs.ReadFile(files, name)
			if err != nil {
				return err
			}
			hash := fmt.Sprintf("%x", sha256.Sum256(sql))
			if i < len(history) {
				if history[i] != (record{name, hash}) {
					return fmt.Errorf("applied migration %s differs from this build", history[i].Name)
				}
				continue
			}
			if _, err := tx.Exec(ctx, string(sql)); err != nil {
				return fmt.Errorf("apply %s: %w", name, err)
			}
			if _, err := tx.Exec(ctx, "insert into public.alloy_migration (name, sha256) values ($1,$2)", name, hash); err != nil {
				return fmt.Errorf("record %s: %w", name, err)
			}
			applied = append(applied, name)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return applied, nil
}
