package cache

import (
	"context"
	"sync"

	"golang.org/x/sync/singleflight"

	"github.com/huynhanx03/go-common/pkg/logger"
)

// Config selects the optional in-process and shared cache tiers.
type Config struct {
	L1     L1Engine
	L2     L2Engine
	Logger *logger.Logger
}

// Cache coordinates the configured cache tiers.
type Cache struct {
	tiers        tierCoordinator
	sf           singleflight.Group
	l1sf         singleflight.Group
	shutdownOnce sync.Once
	shutdownErr  error

	refreshMu     sync.Mutex
	refreshCtx    context.Context
	refreshCancel context.CancelFunc
	refreshDone   chan struct{}
	refreshCount  int
	refreshClosed bool
}

// New creates a cache using at least one tier and the shared logger.
func New(config Config) (*Cache, error) {
	if config.Logger == nil || (config.L1 == nil && config.L2 == nil) {
		return nil, ErrInvalidConfig
	}
	refreshCtx, refreshCancel := context.WithCancel(context.Background())
	refreshDone := make(chan struct{})
	close(refreshDone)
	return &Cache{
		tiers:         tierCoordinator{l1: config.L1, l2: config.L2, log: config.Logger},
		refreshCtx:    refreshCtx,
		refreshCancel: refreshCancel,
		refreshDone:   refreshDone,
	}, nil
}

// HasL1 reports whether this cache uses a process-local tier.
func (c *Cache) HasL1() bool {
	return c.tiers.l1 != nil
}

// HasL2 reports whether this cache uses a shared byte tier.
func (c *Cache) HasL2() bool {
	return c.tiers.l2 != nil
}

// Shutdown stops new background refreshes, waits for active refresh loaders,
// and releases every configured cache tier. Stop cache users before calling it.
func (c *Cache) Shutdown(ctx context.Context) error {
	c.refreshMu.Lock()
	if !c.refreshClosed {
		c.refreshClosed = true
		c.refreshCancel()
	}
	done := c.refreshDone
	c.refreshMu.Unlock()

	select {
	case <-done:
	case <-ctx.Done():
		select {
		case <-done:
		default:
			return ctx.Err()
		}
	}
	c.shutdownOnce.Do(func() {
		c.shutdownErr = c.tiers.shutdown(ctx)
	})
	return c.shutdownErr
}

func (c *Cache) startRefresh(sf *singleflight.Group, key string, parent context.Context, load func(context.Context) (any, error)) bool {
	c.refreshMu.Lock()
	defer c.refreshMu.Unlock()
	if c.refreshClosed || !reserveRefreshSlot() {
		return false
	}
	if c.refreshCount == 0 {
		c.refreshDone = make(chan struct{})
	}
	c.refreshCount++

	refreshCtx, cancelDeadline := detachedContext(parent)
	refreshCtx, cancel := context.WithCancel(refreshCtx)
	stopCancel := context.AfterFunc(c.refreshCtx, cancel)
	launchRefresh(sf, key, func() (any, error) {
		return load(refreshCtx)
	}, func() {
		stopCancel()
		cancel()
		cancelDeadline()
		c.finishRefresh()
	})
	return true
}

func (c *Cache) finishRefresh() {
	c.refreshMu.Lock()
	defer c.refreshMu.Unlock()
	c.refreshCount--
	if c.refreshCount == 0 {
		close(c.refreshDone)
	}
}
