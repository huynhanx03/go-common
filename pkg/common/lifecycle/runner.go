package lifecycle

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"runtime/debug"
	"strconv"
	"sync"

	commonbytes "github.com/huynhanx03/go-common/pkg/bytes"
	"github.com/huynhanx03/go-common/pkg/logger"
)

const maxPanicStackBytes = 32 << 10

type runnerState uint8

const (
	stateNew runnerState = iota
	stateRunning
	stateStopping
	stateStopped
)

type registration struct {
	name      string
	component Component
	cleanup   Cleanup
	options   ComponentOptions
}

type runResult struct {
	registration registration
	err          error
}

// Runner owns component and cleanup registration, cancellation, and bounded
// shutdown. It drains components before releasing resources. It is safe for
// concurrent Run and Shutdown calls. The caller owns the logger and must keep
// it open until shutdown returns.
type Runner struct {
	logger        *logger.Logger
	mu            sync.Mutex
	options       Options
	state         runnerState
	registrations []registration
	runCancel     context.CancelFunc
	runDone       chan struct{}
	runActive     map[string]struct{}
	runRemaining  int
	shutdownDone  chan struct{}
	shutdownErr   error
}

// New constructs a lifecycle runner.
func New(log *logger.Logger, options Options) (*Runner, error) {
	if log == nil {
		return nil, ErrInvalidOptions
	}
	options = options.withDefaults()
	if options.ShutdownTimeout <= 0 ||
		options.ShutdownTimeout > maximumShutdownTimeout ||
		options.MaxRegistrations <= 0 ||
		options.MaxRegistrations > maximumRegistrations {
		return nil, ErrInvalidOptions
	}
	return &Runner{
		logger:       log,
		options:      options,
		state:        stateNew,
		shutdownDone: make(chan struct{}),
	}, nil
}

// Add registers a runnable component. Registration is only allowed before Run
// or Shutdown starts.
func (runner *Runner) Add(component Component, options ComponentOptions) error {
	if runner == nil {
		return ErrInvalidState
	}
	if isNilComponent(component) {
		return ErrInvalidRegistration
	}
	if options.ShutdownTimeout < 0 || options.ShutdownTimeout > maximumShutdownTimeout {
		return ErrInvalidOptions
	}

	name, err := safeComponentName(component)
	if err != nil || !validRegistrationName(name) {
		return errors.Join(ErrInvalidRegistration, err)
	}
	if options.ShutdownTimeout == 0 {
		options.ShutdownTimeout = runner.options.ShutdownTimeout
	}
	return runner.add(registration{
		name:      name,
		component: component,
		options:   options,
	})
}

// AddCleanup registers resource cleanup that does not need a Run loop. Cleanup
// callbacks run after all components have shut down and drained, in reverse
// registration order, with a bounded context.
func (runner *Runner) AddCleanup(name string, cleanup Cleanup) error {
	if runner == nil {
		return ErrInvalidState
	}
	if cleanup == nil || !validRegistrationName(name) {
		return ErrInvalidRegistration
	}
	return runner.add(registration{name: name, cleanup: cleanup})
}

func (runner *Runner) add(item registration) error {
	runner.mu.Lock()
	defer runner.mu.Unlock()
	if runner.state != stateNew {
		return ErrInvalidState
	}
	if len(runner.registrations) >= runner.options.MaxRegistrations {
		return fmt.Errorf("%w: maximum %d registrations", ErrInvalidOptions, runner.options.MaxRegistrations)
	}
	for _, existing := range runner.registrations {
		if existing.name == item.name {
			return fmt.Errorf("%w: %s", ErrDuplicateRegistration, item.name)
		}
	}
	runner.registrations = append(runner.registrations, item)
	return nil
}

// Run starts every registered component concurrently and blocks until the
// caller cancels the context or a required component exits unexpectedly. It
// performs bounded shutdown before returning.
func (runner *Runner) Run(ctx context.Context) error {
	if runner == nil {
		return ErrInvalidState
	}
	ctx = nonNilContext(ctx)

	runner.mu.Lock()
	if runner.state != stateNew {
		runner.mu.Unlock()
		return ErrInvalidState
	}
	if err := ctx.Err(); err != nil {
		runner.state = stateStopping
		registrations := append([]registration(nil), runner.registrations...)
		runner.mu.Unlock()
		cleanupContext, cleanupCancel := context.WithTimeout(
			context.WithoutCancel(ctx),
			runner.options.ShutdownTimeout,
		)
		defer cleanupCancel()
		return errors.Join(err, runner.completeShutdown(cleanupContext, registrations))
	}
	runCtx, cancel := context.WithCancel(ctx)
	runner.runCancel = cancel
	runner.state = stateRunning
	registrations := append([]registration(nil), runner.registrations...)
	components := runnableComponents(registrations)
	runner.runDone = make(chan struct{})
	runner.runActive = make(map[string]struct{}, len(components))
	runner.runRemaining = len(components)
	for _, item := range components {
		runner.runActive[item.name] = struct{}{}
	}
	if runner.runRemaining == 0 {
		close(runner.runDone)
	}
	runner.mu.Unlock()
	runLogContext := logger.WithFields(
		runCtx,
		logger.String("component_count", strconv.Itoa(len(components))),
	)
	runner.logger.Info(runLogContext, "lifecycle runner started")

	results := make(chan runResult, len(components))
	for _, item := range components {
		item := item
		go func() {
			entryContext := logger.WithFields(
				runCtx,
				logger.String("lifecycle_name", item.name),
				logger.String("required", strconv.FormatBool(item.options.Required)),
			)
			runner.logger.Debug(entryContext, "lifecycle component starting")
			err := safeRun(item, runCtx)
			if runCtx.Err() == nil {
				switch {
				case err != nil && item.options.Required:
					runner.logger.Error(entryContext, "lifecycle required component stopped unexpectedly")
				case err != nil:
					runner.logger.Warn(entryContext, "lifecycle optional component stopped")
				default:
					runner.logger.Info(entryContext, "lifecycle component stopped")
				}
			}
			results <- runResult{registration: item, err: err}
			runner.completeRun(item.name)
		}()
	}

	var primary error

waitForStop:
	for {
		select {
		case <-runCtx.Done():
			break waitForStop
		case result := <-results:
			if runCtx.Err() != nil || !result.registration.options.Required {
				continue
			}
			if result.err == nil {
				result.err = ErrUnexpectedExit
			}
			primary = &RegistrationError{
				Name:      result.registration.name,
				Operation: "run",
				Err:       result.err,
			}
			cancel()
			break waitForStop
		}
	}

	// Shutdown must start before waiting for every Run method. Some valid
	// components use Shutdown to release resources that their Run loop is
	// waiting on. The outer deadline also bounds components that violate the
	// cancellation contract, which Go cannot forcibly terminate.
	cleanupContext, cleanupCancel := context.WithTimeout(
		context.WithoutCancel(ctx),
		runner.options.ShutdownTimeout,
	)
	defer cleanupCancel()
	shutdownErr := runner.Shutdown(cleanupContext)
	runner.logger.Info(runLogContext, "lifecycle runner stopped")
	return errors.Join(primary, shutdownErr)
}

// Shutdown cancels component Run contexts, shuts components down in reverse
// registration order, waits for them to drain, then cleans up resources in
// reverse registration order. Concurrent and repeated callers share the result.
func (runner *Runner) Shutdown(ctx context.Context) error {
	if runner == nil {
		return ErrInvalidState
	}
	ctx = nonNilContext(ctx)

	runner.mu.Lock()
	switch runner.state {
	case stateStopped:
		err := runner.shutdownErr
		runner.mu.Unlock()
		return err
	case stateStopping:
		done := runner.shutdownDone
		runner.mu.Unlock()
		select {
		case <-done:
			runner.mu.Lock()
			err := runner.shutdownErr
			runner.mu.Unlock()
			return err
		case <-ctx.Done():
			return ctx.Err()
		}
	case stateNew, stateRunning:
		runner.state = stateStopping
	default:
		runner.mu.Unlock()
		return ErrInvalidState
	}
	if runner.runCancel != nil {
		runner.runCancel()
	}
	registrations := append([]registration(nil), runner.registrations...)
	runner.mu.Unlock()

	return runner.completeShutdown(ctx, registrations)
}

func (runner *Runner) completeShutdown(ctx context.Context, registrations []registration) error {
	shutdownErr := runner.shutdown(ctx, registrations)
	runner.mu.Lock()
	runner.shutdownErr = shutdownErr
	runner.state = stateStopped
	close(runner.shutdownDone)
	runner.mu.Unlock()
	return shutdownErr
}

func (runner *Runner) shutdown(ctx context.Context, registrations []registration) error {
	totalCtx, cancel := context.WithTimeout(ctx, runner.options.ShutdownTimeout)
	defer cancel()

	var failures []error
	type shutdownCall struct {
		name string
		done <-chan struct{}
	}
	calls := make([]shutdownCall, 0, len(registrations))
	components := runnableComponents(registrations)
	for index := len(registrations) - 1; index >= 0; index-- {
		item := registrations[index]
		if item.component == nil {
			continue
		}

		componentCtx, componentCancel := context.WithTimeout(totalCtx, item.options.ShutdownTimeout)
		entryContext := logger.WithFields(componentCtx, logger.String("lifecycle_name", item.name))
		runner.logger.Debug(entryContext, "lifecycle component shutdown starting")
		done, err := boundedShutdown(componentCtx, item)
		componentCancel()
		calls = append(calls, shutdownCall{name: item.name, done: done})
		if err != nil {
			runner.logger.Error(entryContext, "lifecycle component shutdown failed")
			failures = append(failures, &RegistrationError{
				Name:      item.name,
				Operation: "shutdown",
				Err:       err,
			})
			continue
		}
		runner.logger.Info(entryContext, "lifecycle component shutdown complete")
	}

	for _, call := range calls {
		if err := waitForCompletion(totalCtx, call.done); err != nil {
			failures = append(failures, &RegistrationError{
				Name:      call.name,
				Operation: "shutdown drain",
				Err:       err,
			})
		}
	}
	if err := runner.waitForRuns(totalCtx, components); err != nil {
		failures = append(failures, err)
	}
	if len(failures) != 0 {
		runner.logger.Warn(totalCtx, "lifecycle resource cleanup skipped after component shutdown failure")
		return errors.Join(failures...)
	}

	for index := len(registrations) - 1; index >= 0; index-- {
		item := registrations[index]
		if item.cleanup == nil {
			continue
		}
		if err := totalCtx.Err(); err != nil {
			failures = append(failures, &RegistrationError{
				Name:      item.name,
				Operation: "cleanup",
				Err:       err,
			})
			break
		}
		entryContext := logger.WithFields(totalCtx, logger.String("lifecycle_name", item.name))
		runner.logger.Debug(entryContext, "lifecycle cleanup starting")
		err := boundedCleanup(totalCtx, item)
		if err != nil {
			runner.logger.Error(entryContext, "lifecycle cleanup failed")
			failures = append(failures, &RegistrationError{
				Name:      item.name,
				Operation: "cleanup",
				Err:       err,
			})
			continue
		}
		runner.logger.Info(entryContext, "lifecycle cleanup complete")
	}
	return errors.Join(failures...)
}

func safeRun(item registration, ctx context.Context) (err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			err = panicError(recovered)
		}
	}()
	return item.component.Run(ctx)
}

func boundedShutdown(ctx context.Context, item registration) (<-chan struct{}, error) {
	result := make(chan error, 1)
	done := make(chan struct{})
	go func() {
		defer close(done)
		result <- safeShutdown(item, ctx)
	}()
	select {
	case err := <-result:
		return done, err
	case <-ctx.Done():
		select {
		case err := <-result:
			return done, err
		default:
			return done, ctx.Err()
		}
	}
}

func boundedCleanup(ctx context.Context, item registration) error {
	result := make(chan error, 1)
	go func() {
		result <- safeCleanup(item, ctx)
	}()
	select {
	case err := <-result:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

func safeShutdown(item registration, ctx context.Context) (err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			err = panicError(recovered)
		}
	}()
	return item.component.Shutdown(ctx)
}

func safeCleanup(item registration, ctx context.Context) (err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			err = panicError(recovered)
		}
	}()
	return item.cleanup(ctx)
}

func (runner *Runner) completeRun(name string) {
	runner.mu.Lock()
	defer runner.mu.Unlock()
	delete(runner.runActive, name)
	runner.runRemaining--
	if runner.runRemaining == 0 {
		close(runner.runDone)
	}
}

func (runner *Runner) waitForRuns(ctx context.Context, registrations []registration) error {
	runner.mu.Lock()
	done := runner.runDone
	runner.mu.Unlock()
	if done == nil {
		return nil
	}

	select {
	case <-done:
		return nil
	default:
	}
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		select {
		case <-done:
			return nil
		default:
			runner.mu.Lock()
			active := make(map[string]struct{}, len(runner.runActive))
			for name := range runner.runActive {
				active[name] = struct{}{}
			}
			runner.mu.Unlock()
			return runDrainError(registrations, active, ctx.Err())
		}
	}
}

func waitForCompletion(ctx context.Context, done <-chan struct{}) error {
	select {
	case <-done:
		return nil
	default:
	}
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		select {
		case <-done:
			return nil
		default:
			return ctx.Err()
		}
	}
}

func safeComponentName(component Component) (name string, err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			err = panicError(recovered)
		}
	}()
	return component.Name(), nil
}

func panicError(value any) error {
	stack := debug.Stack()
	if len(stack) > maxPanicStackBytes {
		stack = stack[:maxPanicStackBytes]
	}
	return fmt.Errorf("%w: panic_type=%T\n%s", ErrLifecyclePanic, value, stack)
}

func runDrainError(registrations []registration, active map[string]struct{}, cause error) error {
	var failures []error
	for _, item := range registrations {
		if _, exists := active[item.name]; !exists {
			continue
		}
		failures = append(failures, &RegistrationError{
			Name:      item.name,
			Operation: "drain",
			Err:       cause,
		})
	}
	return errors.Join(failures...)
}

func validRegistrationName(name string) bool {
	if len(name) == 0 || len(name) > maxRegistrationNameBytes {
		return false
	}
	for index := 0; index < len(name); index++ {
		if !commonbytes.IsASCIIIdentifierByte(name[index]) {
			return false
		}
	}
	return true
}

func runnableComponents(registrations []registration) []registration {
	components := make([]registration, 0, len(registrations))
	for _, item := range registrations {
		if item.component != nil {
			components = append(components, item)
		}
	}
	return components
}

func isNilComponent(component Component) bool {
	if component == nil {
		return true
	}
	value := reflect.ValueOf(component)
	switch value.Kind() {
	case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Pointer, reflect.Slice:
		return value.IsNil()
	default:
		return false
	}
}

func nonNilContext(ctx context.Context) context.Context {
	if ctx == nil {
		return context.Background()
	}
	return ctx
}
