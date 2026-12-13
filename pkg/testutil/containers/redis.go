//go:build integration

package containers

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/huynhanx03/go-common/pkg/testutil/internal/dockerhost"
	tcredis "github.com/testcontainers/testcontainers-go/modules/redis"
)

// RedisServer owns one Redis container.
type RedisServer struct {
	address   string
	lifecycle *lifecycle
}

// NewRedis starts a Redis container owned by the caller.
func NewRedis(ctx context.Context) (*RedisServer, error) {
	dockerhost.Ensure(ctx)
	container, err := tcredis.Run(ctx, RedisImage)
	if err != nil {
		startErr := fmt.Errorf("start Redis container: %w", err)
		if container != nil {
			return nil, withCleanupError(startErr, terminateContainer(container))
		}
		return nil, startErr
	}

	address, err := container.Endpoint(ctx, "")
	if err != nil {
		return nil, withCleanupError(fmt.Errorf("get Redis endpoint: %w", err), terminateContainer(container))
	}
	return &RedisServer{
		address:   address,
		lifecycle: newLifecycle(terminateContainer(container)),
	}, nil
}

// Address returns the host-mapped Redis address.
func (server *RedisServer) Address() string { return server.address }

// Close terminates the Redis container.
func (server *RedisServer) Close(ctx context.Context) error { return server.lifecycle.Close(ctx) }

// RedisForTest starts Redis and closes it at test cleanup.
func RedisForTest(t testing.TB) *RedisServer {
	return forTest(t, "Redis container", 3*time.Minute, NewRedis)
}

// Deprecated: use RedisForTest.
func StartRedis(t testing.TB) string {
	t.Helper()
	return RedisForTest(t).Address()
}
