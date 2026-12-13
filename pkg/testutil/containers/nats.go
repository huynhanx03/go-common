//go:build integration

package containers

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/huynhanx03/go-common/pkg/testutil/internal/dockerhost"
	"github.com/testcontainers/testcontainers-go"
	tcnats "github.com/testcontainers/testcontainers-go/modules/nats"
	"github.com/testcontainers/testcontainers-go/wait"
)

// NATSServer owns one JetStream-enabled NATS container.
type NATSServer struct {
	url       string
	lifecycle *lifecycle
}

// NewNATS starts a file-backed JetStream server owned by the caller.
func NewNATS(ctx context.Context) (*NATSServer, error) {
	dockerhost.Ensure(ctx)
	container, err := tcnats.Run(ctx, NATSImage,
		tcnats.WithArgument("sd", "/data"),
		testcontainers.WithAdditionalWaitStrategy(wait.ForLog("Server is ready").WithStartupTimeout(2*time.Minute)),
	)
	if err != nil {
		startErr := fmt.Errorf("start NATS container: %w", err)
		if container != nil {
			return nil, withCleanupError(startErr, terminateContainer(container))
		}
		return nil, startErr
	}

	address, err := container.ConnectionString(ctx)
	if err != nil {
		return nil, withCleanupError(fmt.Errorf("get NATS connection string: %w", err), terminateContainer(container))
	}
	return &NATSServer{
		url:       address,
		lifecycle: newLifecycle(terminateContainer(container)),
	}, nil
}

// URL returns the host-mapped client URL.
func (server *NATSServer) URL() string { return server.url }

// Close terminates the NATS container.
func (server *NATSServer) Close(ctx context.Context) error { return server.lifecycle.Close(ctx) }

// NATSForTest starts NATS and closes it at test cleanup.
func NATSForTest(t testing.TB) *NATSServer {
	return forTest(t, "NATS container", 3*time.Minute, NewNATS)
}

// Deprecated: use NATSForTest or NewNATS.
func StartNATS(ctx context.Context) (*NATSServer, error) { return NewNATS(ctx) }
