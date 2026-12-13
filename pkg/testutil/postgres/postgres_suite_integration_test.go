//go:build integration

package postgres

import (
	"context"
	"database/sql"
	"testing"
	"time"

	_ "github.com/lib/pq"
)

func TestContainerUsesConfiguredDatabase(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	config := DefaultConfig()
	config.Database = "suite_test"
	config.Username = "suite_user"
	config.Password = "suite_password"
	container, err := Start(ctx, config)
	if err != nil {
		t.Fatalf("start PostgreSQL container: %v", err)
	}
	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), containerCloseLimit)
		defer cleanupCancel()
		if err := container.Close(cleanupCtx); err != nil {
			t.Errorf("close PostgreSQL container: %v", err)
		}
	})

	database, err := sql.Open("postgres", container.ConnectionString())
	if err != nil {
		t.Fatalf("open PostgreSQL connection: %v", err)
	}
	t.Cleanup(func() {
		if err := database.Close(); err != nil {
			t.Errorf("close PostgreSQL connection: %v", err)
		}
	})

	if err := database.PingContext(ctx); err != nil {
		t.Fatalf("connect to PostgreSQL container: %v", err)
	}

	var databaseName string
	if err := database.QueryRowContext(ctx, "SELECT current_database()").Scan(&databaseName); err != nil {
		t.Fatalf("read active PostgreSQL database: %v", err)
	}
	if databaseName != "suite_test" {
		t.Fatalf("active database = %q, want %q", databaseName, "suite_test")
	}
}
