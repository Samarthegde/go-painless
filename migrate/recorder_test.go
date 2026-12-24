package migrate_test

import (
	"context"
	"testing"
	"time"

	"github.com/Samarthegde/go-painless/migrate"
)

func TestAppliedWithoutTable(t *testing.T) {
	conn := testConn(t)
	applied, err := migrate.Applied(context.Background(), conn)
	if err != nil {
		t.Fatal(err)
	}
	if len(applied) != 0 {
		t.Errorf("Applied = %v, want none", applied)
	}
	if queryOne[bool](t, conn, "SELECT to_regclass('painless_migrations') IS NOT NULL") {
		t.Error("Applied created the migrations table")
	}
}

func TestRecorder(t *testing.T) {
	conn := testConn(t)
	g := graphOf(t, shopMigrations())
	start := time.Now().Add(-time.Minute)
	mustMigrate(t, conn, g, "catalog", "0001")

	checkList(t, "painless_migrations columns", columns(t, conn, migrate.MigrationsTable), []string{
		"id bigint NOT NULL", "app character varying(255) NOT NULL", "name character varying(255) NOT NULL",
		"applied_at timestamp with time zone NOT NULL",
	})
	checkList(t, "painless_migrations constraints", constraints(t, conn, migrate.MigrationsTable), []string{
		"PRIMARY KEY (id)", "UNIQUE (app, name)",
	})
	applied, err := migrate.Applied(context.Background(), conn)
	if err != nil {
		t.Fatal(err)
	}
	at, ok := applied[dep("catalog", "0001_initial")]
	if len(applied) != 1 || !ok {
		t.Fatalf("Applied = %v, want only catalog.0001_initial", applied)
	}
	if at.Before(start) || at.Location() != time.UTC {
		t.Errorf("applied_at = %v, want a recent UTC time", at)
	}

	mustMigrate(t, conn, g, "catalog", "zero")
	applied, err = migrate.Applied(context.Background(), conn)
	if err != nil {
		t.Fatal(err)
	}
	if len(applied) != 0 {
		t.Errorf("Applied after rollback = %v, want none", applied)
	}
}
