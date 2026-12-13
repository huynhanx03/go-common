//go:build integration

package containers

import (
	"context"
	"fmt"
	"io"
	"testing"
	"time"

	"github.com/huynhanx03/go-common/pkg/testutil/internal/dockerhost"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"
)

const temporalStartupTimeout = 3 * time.Minute

// TemporalServer owns a local file-backed Temporal development server.
type TemporalServer struct {
	container testcontainers.Container
	address   string
	lifecycle *lifecycle
}

// NewTemporal starts one isolated Temporal server owned by the caller.
func NewTemporal(ctx context.Context) (*TemporalServer, error) {
	dockerhost.Ensure(ctx)
	container, err := testcontainers.Run(ctx, TemporalImage,
		testcontainers.WithExposedPorts("7233/tcp", "8233/tcp"),
		testcontainers.WithCmd(
			"server", "start-dev",
			"--ip", "0.0.0.0",
			"--ui-ip", "0.0.0.0",
			"--port", "7233",
			"--ui-port", "8233",
			"--db-filename", "/tmp/temporal.db",
		),
		testcontainers.WithWaitStrategy(wait.ForListeningPort("7233/tcp").WithStartupTimeout(temporalStartupTimeout)),
	)
	if err != nil {
		return nil, fmt.Errorf("start %s container: %w", TemporalImage, err)
	}

	server := &TemporalServer{
		container: container,
		lifecycle: newLifecycle(terminateContainer(container)),
	}
	address, err := container.Endpoint(ctx, "")
	if err != nil {
		return nil, withCleanupError(fmt.Errorf("get %s endpoint: %w", TemporalImage, err), server.Close)
	}
	server.address = address
	if err := server.waitReady(ctx); err != nil {
		return nil, withCleanupError(fmt.Errorf("wait for Temporal server: %w", err), server.Close)
	}
	return server, nil
}

// Address returns the host-mapped Temporal gRPC address.
func (server *TemporalServer) Address() string { return server.address }

// Close terminates the Temporal container.
func (server *TemporalServer) Close(ctx context.Context) error { return server.lifecycle.Close(ctx) }

// Restart restarts the same container and waits for the server to become ready.
func (server *TemporalServer) Restart(ctx context.Context) error {
	if err := server.container.Stop(ctx, nil); err != nil {
		return fmt.Errorf("stop Temporal server: %w", err)
	}
	if err := server.container.Start(ctx); err != nil {
		return fmt.Errorf("start Temporal server: %w", err)
	}
	address, err := server.container.Endpoint(ctx, "")
	if err != nil {
		return fmt.Errorf("get restarted Temporal endpoint: %w", err)
	}
	server.address = address
	return server.waitReady(ctx)
}

// TemporalForTest starts Temporal and closes it at test cleanup.
func TemporalForTest(t testing.TB) *TemporalServer {
	return forTest(t, "Temporal server", 4*time.Minute, NewTemporal)
}

// Deprecated: use TemporalForTest.
func StartTemporal(t testing.TB) *TemporalServer {
	t.Helper()
	return TemporalForTest(t)
}

func (server *TemporalServer) waitReady(ctx context.Context) error {
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	var lastOutput string
	for {
		exitCode, output, err := server.container.Exec(ctx, []string{"temporal", "operator", "cluster", "health"})
		if output != nil {
			response, readErr := io.ReadAll(output)
			if readErr == nil {
				lastOutput = string(response)
			}
		}
		if err == nil && exitCode == 0 {
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("Temporal server is not ready: %s: %w", lastOutput, ctx.Err())
		case <-ticker.C:
		}
	}
}
