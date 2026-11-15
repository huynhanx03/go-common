package i18n

import (
	"context"
	"errors"
	"math"
	"sync"
	"sync/atomic"
	"time"

	"github.com/huynhanx03/go-common/pkg/common/cache"
	"github.com/huynhanx03/go-common/pkg/settings"
)

// ClientConfig borrows a service-owned repository and the shared cache.
type ClientConfig struct {
	Repository Repository
	Cache      *cache.Cache
}

// Client translates one service domain. Its L1 cache stores only keys that
// have been requested, with all locale rows for each such key.
type Client struct {
	domain        string
	defaultLocale string
	repository    Repository
	cache         *cache.Cache
	ttl           time.Duration
	sourceTimeout time.Duration
	closed        atomic.Bool
	closeOnce     sync.Once
}

func New(ctx context.Context, config settings.I18n, dependencies ClientConfig) (*Client, error) {
	if err := contextOK(ctx); err != nil {
		return nil, err
	}
	if ValidateDomain(config.Domain) != nil || isNil(dependencies.Repository) || dependencies.Cache == nil || !dependencies.Cache.HasL1() {
		return nil, ErrInvalidConfig
	}
	if _, err := parseLocale(config.DefaultLocale); err != nil {
		return nil, ErrInvalidConfig
	}
	ttl, err := secondsOrDefault(config.CacheTTLSeconds, DefaultCacheTTLSeconds)
	if err != nil {
		return nil, err
	}
	timeout, err := secondsOrDefault(config.SourceTimeoutSeconds, DefaultSourceTimeoutSeconds)
	if err != nil {
		return nil, err
	}
	return &Client{
		domain: config.Domain, defaultLocale: config.DefaultLocale,
		repository: dependencies.Repository, cache: dependencies.Cache,
		ttl: ttl, sourceTimeout: timeout,
	}, nil
}

func secondsOrDefault(seconds, defaultSeconds int) (time.Duration, error) {
	if seconds == 0 {
		seconds = defaultSeconds
	}
	if seconds < 1 || int64(seconds) > math.MaxInt64/int64(time.Second) {
		return 0, ErrInvalidConfig
	}
	return time.Duration(seconds) * time.Second, nil
}

func (c *Client) Translate(ctx context.Context, key string, options Options) (Result, error) {
	if c == nil || isNil(c.repository) || c.cache == nil {
		return Result{}, ErrInvalidConfig
	}
	if c.closed.Load() {
		return Result{}, ErrClosed
	}
	if err := contextOK(ctx); err != nil {
		return Result{}, err
	}
	if !identifier(key) {
		return Result{}, ErrInvalidDefinition
	}
	if options.Locale == "" {
		options.Locale = c.defaultLocale
	}
	if _, err := parseLocale(options.Locale); err != nil {
		return Result{}, ErrInvalidParams
	}
	message, err := cache.Fetch[*compiledMessage](ctx, c.cache, messageCacheKey(c.domain, key), c.ttl, func(loadCtx context.Context) (*compiledMessage, error) {
		loadCtx, cancel := context.WithTimeout(loadCtx, c.sourceTimeout)
		defer cancel()
		entries, err := c.repository.LoadKey(loadCtx, c.domain, key)
		if err != nil {
			return nil, storageError(err)
		}
		return compileMessage(c.domain, key, c.defaultLocale, entries)
	}, cache.L1Only())
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return Result{Text: key, Locale: options.Locale}, ErrNotFound
		}
		return Result{}, err
	}
	return render(message, options.Locale, key, options)
}

// Close stops new calls. Repository and cache lifetimes remain service-owned.
func (c *Client) Close() error {
	if c != nil {
		c.closeOnce.Do(func() { c.closed.Store(true) })
	}
	return nil
}
