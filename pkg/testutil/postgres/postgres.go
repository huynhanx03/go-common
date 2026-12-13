//go:build integration

package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/huynhanx03/go-common/pkg/testutil/internal/dockerhost"
	_ "github.com/lib/pq"
	"github.com/testcontainers/testcontainers-go"
	tcpostgres "github.com/testcontainers/testcontainers-go/modules/postgres"
)

const (
	defaultDatabase     = "go_common_test"
	defaultUsername     = "postgres"
	defaultPassword     = "postgres"
	containerCloseLimit = 30 * time.Second
	queryTimeout        = 10 * time.Second
)

var testSchemaSequence atomic.Uint64

// Config selects the PostgreSQL image and credentials for a test database.
// Empty fields use the shared test defaults.
type Config struct {
	Image    string
	Database string
	Username string
	Password string
}

// DefaultConfig returns the standard go-common test database settings.
func DefaultConfig() Config {
	return Config{
		Image:    Image,
		Database: defaultDatabase,
		Username: defaultUsername,
		Password: defaultPassword,
	}
}

func (config Config) withDefaults() Config {
	defaults := DefaultConfig()
	if config.Image == "" {
		config.Image = defaults.Image
	}
	if config.Database == "" {
		config.Database = defaults.Database
	}
	if config.Username == "" {
		config.Username = defaults.Username
	}
	if config.Password == "" {
		config.Password = defaults.Password
	}
	return config
}

// Container owns a PostgreSQL Testcontainer for a complete test suite.
type Container struct {
	container  testcontainers.Container
	connection string
}

// Start starts one PostgreSQL container. The caller owns its lifecycle and
// must call Close.
func Start(ctx context.Context, config Config) (*Container, error) {
	config = config.withDefaults()
	dockerhost.Ensure(ctx)

	container, err := tcpostgres.Run(ctx, config.Image,
		tcpostgres.WithDatabase(config.Database),
		tcpostgres.WithUsername(config.Username),
		tcpostgres.WithPassword(config.Password),
		tcpostgres.BasicWaitStrategies(),
	)
	if err != nil {
		startErr := fmt.Errorf("start PostgreSQL container: %w", err)
		if container != nil {
			cleanupCtx, cancel := context.WithTimeout(context.Background(), containerCloseLimit)
			defer cancel()
			if cleanupErr := container.Terminate(cleanupCtx); cleanupErr != nil {
				return nil, errors.Join(startErr, fmt.Errorf("terminate partial PostgreSQL container: %w", cleanupErr))
			}
		}
		return nil, startErr
	}

	endpoint, err := container.Endpoint(ctx, "")
	if err != nil {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), containerCloseLimit)
		defer cancel()
		endpointErr := fmt.Errorf("get PostgreSQL container endpoint: %w", err)
		if cleanupErr := container.Terminate(cleanupCtx); cleanupErr != nil {
			return nil, errors.Join(endpointErr, fmt.Errorf("terminate partial PostgreSQL container: %w", cleanupErr))
		}
		return nil, endpointErr
	}

	return &Container{
		container:  container,
		connection: connectionString(config, endpoint),
	}, nil
}

// ConnectionString returns the PostgreSQL connection URL.
func (container *Container) ConnectionString() string {
	return container.connection
}

// Close terminates the PostgreSQL container.
func (container *Container) Close(ctx context.Context) error {
	if err := container.container.Terminate(ctx); err != nil {
		return fmt.Errorf("terminate PostgreSQL container: %w", err)
	}
	return nil
}

// StartForTest starts an isolated PostgreSQL container and stops it during
// test cleanup. Use Start when the suite owns the container lifetime.
func StartForTest(t testing.TB) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	t.Cleanup(cancel)
	config := Config{
		Image:    Image,
		Database: "toggle_test",
		Username: "toggle_test",
		Password: "toggle_test",
	}
	container, err := Start(ctx, config)
	if err != nil {
		t.Fatalf("start %s container: %v", config.Image, err)
	}
	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), containerCloseLimit)
		defer cleanupCancel()
		if err := container.Close(cleanupCtx); err != nil {
			t.Errorf("terminate %s container: %v", config.Image, err)
		}
	})
	return container.ConnectionString()
}

// CreateSchemaForTest creates a test-owned schema on an existing PostgreSQL
// server and returns a connection URL that uses it as the search path.
func CreateSchemaForTest(t testing.TB, serverConnection string) string {
	t.Helper()

	connectionURL, err := url.Parse(serverConnection)
	if err != nil {
		t.Fatalf("parse PostgreSQL connection URL: %v", err)
	}
	if connectionURL.Scheme != "postgres" {
		t.Fatalf("PostgreSQL connection URL scheme = %q, want %q", connectionURL.Scheme, "postgres")
	}

	schema := fmt.Sprintf("go_common_test_%d_%d", os.Getpid(), testSchemaSequence.Add(1))
	adminDB, err := sql.Open("postgres", serverConnection)
	if err != nil {
		t.Fatalf("open PostgreSQL admin connection: %v", err)
	}
	defer adminDB.Close()

	createCtx, cancel := context.WithTimeout(context.Background(), queryTimeout)
	defer cancel()
	if _, err := adminDB.ExecContext(createCtx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatalf("create PostgreSQL test schema %q: %v", schema, err)
	}

	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), queryTimeout)
		defer cleanupCancel()
		db, err := sql.Open("postgres", serverConnection)
		if err != nil {
			t.Errorf("open PostgreSQL cleanup connection: %v", err)
			return
		}
		defer func() {
			if err := db.Close(); err != nil {
				t.Errorf("close PostgreSQL cleanup connection: %v", err)
			}
		}()
		if _, err := db.ExecContext(cleanupCtx, "DROP SCHEMA IF EXISTS "+schema+" CASCADE"); err != nil {
			t.Errorf("drop PostgreSQL test schema %q: %v", schema, err)
		}
	})

	query := connectionURL.Query()
	query.Set("search_path", schema)
	connectionURL.RawQuery = query.Encode()
	return connectionURL.String()
}

func connectionString(config Config, endpoint string) string {
	connection := url.URL{
		Scheme: "postgres",
		User:   url.UserPassword(config.Username, config.Password),
		Host:   endpoint,
		Path:   config.Database,
	}
	query := connection.Query()
	query.Set("sslmode", "disable")
	connection.RawQuery = query.Encode()
	return connection.String()
}
