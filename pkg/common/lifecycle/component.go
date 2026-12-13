// Package lifecycle runs long-lived application components and coordinates
// their shutdown with registered resource cleanup.
package lifecycle

import (
	"context"
	"time"
)

const (
	defaultShutdownTimeout   = 30 * time.Second
	defaultMaxRegistrations  = 128
	maximumShutdownTimeout   = 24 * time.Hour
	maximumRegistrations     = 4096
	maxRegistrationNameBytes = 64
)

// Component is a long-running process component. Run must honor context
// cancellation. Shutdown must stop admitting work, finish or roll back
// in-flight transactions, drain background work, and return only when the
// component no longer uses process resources. It must be idempotent and honor
// its deadline.
type Component interface {
	Name() string
	Run(ctx context.Context) error
	Shutdown(ctx context.Context) error
}

// ComponentOptions describes failure and shutdown semantics for a component.
type ComponentOptions struct {
	Required        bool
	ShutdownTimeout time.Duration
}

// Cleanup releases a resource after all components have shut down and drained.
// The runner passes its bounded shutdown context to the cleanup.
type Cleanup func(context.Context) error

// Options configures the lifecycle runner.
type Options struct {
	// ShutdownTimeout is the total shutdown budget. Zero uses 30 seconds.
	ShutdownTimeout time.Duration
	// MaxRegistrations bounds components and cleanup callbacks. Zero uses 128.
	MaxRegistrations int
}

func (options Options) withDefaults() Options {
	if options.ShutdownTimeout == 0 {
		options.ShutdownTimeout = defaultShutdownTimeout
	}
	if options.MaxRegistrations == 0 {
		options.MaxRegistrations = defaultMaxRegistrations
	}
	return options
}
