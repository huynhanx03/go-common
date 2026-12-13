//go:build integration

package containers

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/testcontainers/testcontainers-go"
)

const containerCloseTimeout = 30 * time.Second

type lifecycle struct {
	action *closeAction
}

func newLifecycle(closeFn func(context.Context) error) *lifecycle {
	return &lifecycle{action: newCloseAction(closeFn)}
}

func (lifecycle *lifecycle) Close(ctx context.Context) error {
	if lifecycle == nil || lifecycle.action == nil {
		return nil
	}
	return lifecycle.action.Close(ctx)
}

type closeAction struct {
	closeFn func(context.Context) error
	mu      sync.Mutex
	closed  bool
}

func newCloseAction(closeFn func(context.Context) error) *closeAction {
	return &closeAction{closeFn: closeFn}
}

func (action *closeAction) Close(ctx context.Context) error {
	if action == nil || action.closeFn == nil {
		return nil
	}
	action.mu.Lock()
	defer action.mu.Unlock()
	if action.closed {
		return nil
	}
	if err := action.closeFn(ctx); err != nil {
		return err
	}
	action.closed = true
	return nil
}

func closeReverse(ctx context.Context, closers ...func(context.Context) error) error {
	var errs []error
	for i := len(closers) - 1; i >= 0; i-- {
		if err := closers[i](ctx); err != nil {
			errs = append(errs, fmt.Errorf("close resource %d: %w", i+1, err))
		}
	}
	return errors.Join(errs...)
}

func cleanupFailedResource(closeFn func(context.Context) error) error {
	ctx, cancel := context.WithTimeout(context.Background(), containerCloseTimeout)
	defer cancel()
	return closeFn(ctx)
}

func terminateContainer(container testcontainers.Container) func(context.Context) error {
	return func(ctx context.Context) error { return container.Terminate(ctx) }
}

func withCleanupError(startErr error, closeFn func(context.Context) error) error {
	cleanupErr := cleanupFailedResource(closeFn)
	if cleanupErr == nil {
		return startErr
	}
	return errors.Join(startErr, fmt.Errorf("clean up partial resource: %w", cleanupErr))
}

type closeable interface {
	Close(context.Context) error
}

func forTest[T closeable](t testing.TB, name string, startupTimeout time.Duration, start func(context.Context) (T, error)) T {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), startupTimeout)
	resource, err := start(ctx)
	cancel()
	if err != nil {
		t.Fatalf("start %s: %v", name, err)
	}

	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), containerCloseTimeout)
		defer cleanupCancel()
		if err := resource.Close(cleanupCtx); err != nil {
			t.Errorf("close %s: %v", name, err)
		}
	})
	return resource
}
