//go:build integration

package containers

import (
	"context"
	"testing"
	"time"

	"github.com/huynhanx03/go-common/pkg/testutil/postgres"
)

// PostgresConfig selects the PostgreSQL image, database, and credentials.
type PostgresConfig = postgres.Config

// PostgresServer owns one PostgreSQL container.
type PostgresServer struct {
	connection string
	lifecycle  *lifecycle
}

// NewPostgres starts a PostgreSQL container owned by the caller.
func NewPostgres(ctx context.Context, config PostgresConfig) (*PostgresServer, error) {
	container, err := postgres.Start(ctx, config)
	if err != nil {
		return nil, err
	}
	return &PostgresServer{
		connection: container.ConnectionString(),
		lifecycle:  newLifecycle(container.Close),
	}, nil
}

// ConnectionString returns the PostgreSQL connection URL.
func (server *PostgresServer) ConnectionString() string { return server.connection }

// SchemaForTest creates a test-owned schema on this server and returns a URL
// whose search path isolates unqualified schema objects. It does not run
// service migrations or isolate database-wide objects and objects explicitly
// placed in another schema.
func (server *PostgresServer) SchemaForTest(t testing.TB) string {
	return postgres.CreateSchemaForTest(t, server.connection)
}

// Close terminates the PostgreSQL container.
func (server *PostgresServer) Close(ctx context.Context) error { return server.lifecycle.Close(ctx) }

// PostgresForTest starts a PostgreSQL container and closes it at test cleanup.
func PostgresForTest(t testing.TB) *PostgresServer {
	return PostgresForTestWithConfig(t, postgres.DefaultConfig())
}

// PostgresForTestWithConfig starts a configured PostgreSQL container for one test.
func PostgresForTestWithConfig(t testing.TB, config PostgresConfig) *PostgresServer {
	return forTest(t, "PostgreSQL container", 3*time.Minute, func(ctx context.Context) (*PostgresServer, error) {
		return NewPostgres(ctx, config)
	})
}

// Deprecated: use PostgresForTest.
func StartPostgres(t testing.TB) string {
	t.Helper()
	config := postgres.DefaultConfig()
	config.Database = "toggle_test"
	config.Username = "toggle_test"
	config.Password = "toggle_test"
	return PostgresForTestWithConfig(t, config).ConnectionString()
}
