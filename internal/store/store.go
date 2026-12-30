// Package store connects to PostgreSQL and keeps its schema up to date.
package store

import (
	"context"
	"embed"
	"fmt"
	"io/fs"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed migrations/*.sql
var migrations embed.FS

// Any fixed number works, as long as every Whisperwell server uses the same one.
const migrationLock = 4_710_233_902

// Open connects to the database at url and applies missing migrations.
func Open(ctx context.Context, url string) (*pgxpool.Pool, error) {
	config, err := pgxpool.ParseConfig(url)
	if err != nil {
		return nil, fmt.Errorf("connect to the database: %w", err)
	}
	// Much here waits for a lock and then reads what whoever had it did. Set it
	// afterwards, because connection poolers refuse connections with parameters that
	// they don't know.
	settings := "SET default_transaction_isolation = 'read committed'"
	if config.ConnConfig.RuntimeParams["jit"] == "" {
		// PostgreSQL overrates what a search costs. Compiling one takes longer than
		// running it. An address with ?jit=on keeps that.
		settings += "; SET jit = off"
	}
	config.AfterConnect = func(ctx context.Context, conn *pgx.Conn) error {
		_, err := conn.Exec(ctx, settings)
		return err
	}
	db, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		return nil, fmt.Errorf("connect to the database: %w", err)
	}
	if err := migrate(ctx, db); err != nil {
		db.Close()
		return nil, fmt.Errorf("prepare the database: %w", err)
	}
	return db, nil
}

// migrate runs the files in migrations/ that haven't run yet, in name order.
// It all happens in one transaction, so a failure changes nothing, and the lock
// lets several servers start at once.
func migrate(ctx context.Context, db *pgxpool.Pool) error {
	files, err := fs.Glob(migrations, "migrations/*.sql")
	if err != nil {
		return err
	}
	return pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", int64(migrationLock)); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (
			name text PRIMARY KEY, applied_at timestamptz NOT NULL DEFAULT now())`); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, "SELECT name FROM schema_migrations")
		if err != nil {
			return err
		}
		names, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return err
		}
		done := map[string]bool{}
		for _, name := range names {
			done[name] = true
		}
		for _, name := range files {
			if done[name] {
				delete(done, name)
				continue
			}
			sql, err := migrations.ReadFile(name)
			if err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, string(sql)); err != nil {
				return fmt.Errorf("%s: %w", name, err)
			}
			if _, err := tx.Exec(ctx, "INSERT INTO schema_migrations (name) VALUES ($1)", name); err != nil {
				return err
			}
		}
		for name := range done {
			return fmt.Errorf("the database was used by a newer Whisperwell: this one doesn't know %s", name)
		}
		return nil
	})
}

// Current checks the entire migration list without preparing the database.
func Current(ctx context.Context, db *pgxpool.Pool) (bool, error) {
	files, err := fs.Glob(migrations, "migrations/*.sql")
	if err != nil {
		return false, err
	}
	var current bool
	err = db.QueryRow(ctx, `SELECT count(*) = cardinality($1::text[]) AND count(*) FILTER (WHERE name = ANY($1)) = count(*) FROM schema_migrations`, files).Scan(&current)
	return current, err
}
