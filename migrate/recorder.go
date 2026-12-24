package migrate

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// MigrationsTable records which migrations have been applied, like Django's
// django_migrations.
const MigrationsTable = "painless_migrations"

// Conn is one database session, such as a *pgx.Conn or a *pgxpool.Conn
// acquired from a pool. migrate holds an advisory lock for the whole run, and
// such a lock belongs to a session, so it needs the same connection
// throughout.
type Conn interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
	Begin(ctx context.Context) (pgx.Tx, error)
}

// ensureMigrationsTable creates the migrations table if it is missing.
func ensureMigrationsTable(ctx context.Context, conn Conn) error {
	_, err := conn.Exec(ctx, `CREATE TABLE IF NOT EXISTS `+quote(MigrationsTable)+` (
    "id" bigserial NOT NULL PRIMARY KEY,
    "app" varchar(255) NOT NULL,
    "name" varchar(255) NOT NULL,
    "applied_at" timestamptz NOT NULL,
    CONSTRAINT "painless_migrations_app_name_uniq" UNIQUE ("app", "name")
)`)
	if err != nil {
		return fmt.Errorf("creating %s: %w", MigrationsTable, err)
	}
	return nil
}

// Applied returns the migrations recorded as applied, by key, with when they
// were applied. A database without the migrations table has none; Applied
// does not create the table.
func Applied(ctx context.Context, conn Conn) (map[Dep]time.Time, error) {
	var exists bool
	if err := conn.QueryRow(ctx, "SELECT to_regclass($1) IS NOT NULL", quote(MigrationsTable)).Scan(&exists); err != nil {
		return nil, fmt.Errorf("looking for %s: %w", MigrationsTable, err)
	}
	applied := map[Dep]time.Time{}
	if !exists {
		return applied, nil
	}
	rows, err := conn.Query(ctx, `SELECT "app", "name", "applied_at" FROM `+quote(MigrationsTable))
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", MigrationsTable, err)
	}
	var (
		d  Dep
		at time.Time
	)
	_, err = pgx.ForEachRow(rows, []any{&d.App, &d.Name, &at}, func() error {
		applied[d] = at.UTC()
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", MigrationsTable, err)
	}
	return applied, nil
}

// recordApplied records d as applied, inside the migration's transaction.
func recordApplied(ctx context.Context, tx pgx.Tx, d Dep) error {
	_, err := tx.Exec(ctx, `INSERT INTO `+quote(MigrationsTable)+` ("app", "name", "applied_at") VALUES ($1, $2, now())`,
		d.App, d.Name)
	if err != nil {
		return fmt.Errorf("recording %s as applied: %w", d, err)
	}
	return nil
}

// recordUnapplied removes d's record, inside the rollback's transaction.
func recordUnapplied(ctx context.Context, tx pgx.Tx, d Dep) error {
	_, err := tx.Exec(ctx, `DELETE FROM `+quote(MigrationsTable)+` WHERE "app" = $1 AND "name" = $2`, d.App, d.Name)
	if err != nil {
		return fmt.Errorf("recording %s as unapplied: %w", d, err)
	}
	return nil
}
