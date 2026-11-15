//go:build integration

package postgres

import (
	"context"
	"fmt"
	"net"
	"net/url"
	"testing"
	"time"

	_ "github.com/lib/pq"
	"github.com/moby/moby/api/types/network"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"
)

const (
	defaultDatabase     = "go_common_test"
	defaultUsername     = "postgres"
	defaultPassword     = "postgres"
	port                = "5432/tcp"
	startupTimeout      = 2 * time.Minute
	containerCloseLimit = 30 * time.Second
)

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
	configureDockerHostForProcess(ctx)

	container, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
		ContainerRequest: testcontainers.ContainerRequest{
			Image:        config.Image,
			ExposedPorts: []string{port},
			Env: map[string]string{
				"POSTGRES_DB":       config.Database,
				"POSTGRES_USER":     config.Username,
				"POSTGRES_PASSWORD": config.Password,
			},
			WaitingFor: wait.ForSQL(port, "postgres", func(host string, containerPort network.Port) string {
				return connectionString(config, net.JoinHostPort(host, containerPort.Port()))
			}).WithStartupTimeout(startupTimeout),
		},
		Started: true,
	})
	if err != nil {
		return nil, fmt.Errorf("start PostgreSQL container: %w", err)
	}

	endpoint, err := container.Endpoint(ctx, "")
	if err != nil {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), containerCloseLimit)
		defer cancel()
		_ = container.Terminate(cleanupCtx)
		return nil, fmt.Errorf("get PostgreSQL container endpoint: %w", err)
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
	return container.container.Terminate(ctx)
}

// StartForTest starts an isolated PostgreSQL container and stops it during
// test cleanup. Use Start when several tests share one database.
func StartForTest(t testing.TB) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	t.Cleanup(cancel)
	configureDockerHost(t, ctx)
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
