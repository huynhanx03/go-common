//go:build integration

// Package ent provides PostgreSQL helpers for Ent integration tests.
package ent

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"github.com/huynhanx03/go-common/pkg/testutil/postgres"
	_ "github.com/lib/pq"
)

const postgresConnectionTimeout = 10 * time.Second

// OpenPostgres starts an isolated PostgreSQL container and returns its SQL
// pool and Ent driver. The helper closes the pool and container during cleanup.
func OpenPostgres(t testing.TB) (*sql.DB, dialect.Driver) {
	t.Helper()
	return OpenPostgresWithDSN(t, postgres.StartForTest(t))
}

// OpenPostgresWithDSN opens an existing PostgreSQL database and returns its SQL
// pool and Ent driver. The helper closes the pool during test cleanup.
func OpenPostgresWithDSN(t testing.TB, dsn string) (*sql.DB, dialect.Driver) {
	t.Helper()
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatalf("open test PostgreSQL: %v", err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Errorf("close test PostgreSQL: %v", err)
		}
	})

	ctx, cancel := context.WithTimeout(context.Background(), postgresConnectionTimeout)
	defer cancel()
	if err := db.PingContext(ctx); err != nil {
		t.Fatalf("connect to test PostgreSQL: %v", err)
	}

	return db, entsql.OpenDB(dialect.Postgres, db)
}
