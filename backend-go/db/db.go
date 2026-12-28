// Package db embeds ordered, immutable PostgreSQL migrations for the Go service.
package db

import (
	"bytes"
	"context"
	"crypto/sha256"
	"embed"
	"errors"
	"fmt"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed migrations/*.sql
var files embed.FS

func Migrate(ctx context.Context, pool *pgxpool.Pool) error {
	return pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(784329021);
     CREATE TABLE IF NOT EXISTS go_migrations(name text PRIMARY KEY,digest bytea NOT NULL,applied_at timestamptz NOT NULL DEFAULT now())`); err != nil {
			return err
		}
		entries, err := files.ReadDir("migrations")
		if err != nil {
			return err
		}
		for _, e := range entries {
			raw, err := files.ReadFile("migrations/" + e.Name())
			if err != nil {
				return err
			}
			sum := sha256.Sum256(raw)
			var prev []byte
			err = tx.QueryRow(ctx, "SELECT digest FROM go_migrations WHERE name=$1", e.Name()).Scan(&prev)
			if err == nil {
				if !bytes.Equal(prev, sum[:]) {
					return fmt.Errorf("migration %s changed after application", e.Name())
				}
				continue
			}
			if !errors.Is(err, pgx.ErrNoRows) {
				return err
			}
			if _, err = tx.Exec(ctx, string(raw)); err != nil {
				return fmt.Errorf("%s: %w", e.Name(), err)
			}
			if _, err = tx.Exec(ctx, "INSERT INTO go_migrations(name,digest) VALUES($1,$2)", e.Name(), sum[:]); err != nil {
				return err
			}
		}
		return nil
	})
}
