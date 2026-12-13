//go:build integration

package containers

import (
	"context"
	"database/sql"
	"testing"
	"time"
)

func TestPostgresServerSchemaForTestIsolatesUnqualifiedTables(t *testing.T) {
	startupCtx, cancelStartup := context.WithTimeout(context.Background(), 3*time.Minute)
	server, err := NewPostgres(startupCtx, PostgresConfig{})
	cancelStartup()
	if err != nil {
		t.Fatalf("start PostgreSQL container: %v", err)
	}
	t.Cleanup(func() {
		closeCtx, cancelClose := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancelClose()
		if err := server.Close(closeCtx); err != nil {
			t.Errorf("close PostgreSQL container: %v", err)
		}
	})

	firstDB := openSchemaTestDatabase(t, server.SchemaForTest(t))
	secondDB := openSchemaTestDatabase(t, server.SchemaForTest(t))

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, err := firstDB.ExecContext(ctx, `CREATE TABLE schema_isolation_record (id integer PRIMARY KEY)`); err != nil {
		t.Fatalf("create table in first test schema: %v", err)
	}

	var firstSchemaSeesTable bool
	if err := firstDB.QueryRowContext(ctx, `SELECT to_regclass('schema_isolation_record') IS NOT NULL`).Scan(&firstSchemaSeesTable); err != nil {
		t.Fatalf("check table visibility in first test schema: %v", err)
	}
	if !firstSchemaSeesTable {
		t.Fatal("table is not visible in the schema where it was created")
	}

	var secondSchemaSeesTable bool
	if err := secondDB.QueryRowContext(ctx, `SELECT to_regclass('schema_isolation_record') IS NOT NULL`).Scan(&secondSchemaSeesTable); err != nil {
		t.Fatalf("check table visibility in second test schema: %v", err)
	}
	if secondSchemaSeesTable {
		t.Fatal("table created in the first test schema is visible in the second test schema")
	}
}

func openSchemaTestDatabase(t *testing.T, connectionString string) *sql.DB {
	t.Helper()
	database, err := sql.Open("postgres", connectionString)
	if err != nil {
		t.Fatalf("open PostgreSQL test schema: %v", err)
	}
	database.SetMaxOpenConns(1)
	t.Cleanup(func() {
		if err := database.Close(); err != nil {
			t.Errorf("close PostgreSQL test schema: %v", err)
		}
	})
	return database
}
