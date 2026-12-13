package websocket

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"

	"github.com/huynhanx03/go-common/pkg/logger"
)

type handlerPayload struct {
	Key   string `json:"key"`
	Value int    `json:"value"`
}

func handlerEnvelope(key string, value int) Envelope {
	data, _ := json.Marshal(handlerPayload{Key: key, Value: value})
	return Envelope{
		Version:   ProtocolVersion,
		Operation: OperationEvent,
		ID:        "handler-message",
		Type:      "handler.test.v1",
		Data:      data,
	}
}

func TestHandlerContextCarriesRequestAndHandlerFields(t *testing.T) {
	t.Parallel()

	core, logs := observer.New(zap.DebugLevel)
	log := logger.Wrap(zap.New(core))
	hub, connection := handlerUnitHub(t, func(hub *Hub) error {
		return On(hub, "handler.test.v1", func(
			ctx context.Context,
			_ *Conn,
			_ *handlerPayload,
		) error {
			log.Info(ctx, "application handler")
			return nil
		})
	})
	hub.logger = log
	connection.ctx = logger.WithRequestID(connection.ctx, "connection-request")

	envelope := handlerEnvelope("aggregate-1", 1)
	envelope.ID = "message-1"
	if err := hub.dispatchApplication(connection, envelope); err != nil {
		t.Fatalf("dispatch: %v", err)
	}

	entries := logs.FilterMessage("application handler").All()
	if len(entries) != 1 {
		t.Fatalf("entries = %d, want 1", len(entries))
	}
	fields := entries[0].ContextMap()
	for key, want := range map[string]any{
		"request_id":    "connection-request",
		"connection_id": "handler-connection",
		"message_id":    "message-1",
		"message_type":  "handler.test.v1",
	} {
		if fields[key] != want {
			t.Fatalf("%s = %v, want %v", key, fields[key], want)
		}
	}
	completed := logs.FilterMessage("websocket handler completed").All()
	if len(completed) != 1 {
		t.Fatalf("completed handler logs = %d, want 1", len(completed))
	}
	completionFields := completed[0].ContextMap()
	if duration, ok := completionFields["duration_ms"].(float64); !ok || duration < 0 {
		t.Fatalf("duration_ms = %#v, want nonnegative numeric milliseconds", completionFields["duration_ms"])
	}
	if _, exists := completionFields["duration"]; exists {
		t.Fatal("legacy duration field is present")
	}
}

func handlerUnitHub(
	t *testing.T,
	register func(*Hub) error,
) (*Hub, *Conn) {
	t.Helper()

	options := mailboxOptions()
	options.MaxInFlightHandlersPerConnection = 4
	options.MaxInFlightHandlers = 8
	hub := registeredHandlerHub(t, options, register)
	connection := newUnitConnection(t, hub, "handler-connection", "user:handler")
	return hub, connection
}

func registeredHandlerHub(
	t *testing.T,
	options Options,
	register func(*Hub) error,
) *Hub {
	t.Helper()

	hub, err := NewHub(testLogger(), options)
	if err != nil {
		t.Fatalf("NewHub: %v", err)
	}
	if err := register(hub); err != nil {
		t.Fatalf("register: %v", err)
	}
	hub.status = hubRunning
	hub.runCtx = context.Background()
	return hub
}

func TestHandlerDefaultIsSerialAndOrderedPerConnection(t *testing.T) {
	t.Parallel()

	started := make(chan int, 2)
	releaseFirst := make(chan struct{})
	hub, connection := handlerUnitHub(t, func(hub *Hub) error {
		return On(hub, "handler.test.v1", func(
			_ context.Context,
			_ *Conn,
			message *handlerPayload,
		) error {
			started <- message.Value
			if message.Value == 1 {
				<-releaseFirst
			}
			return nil
		})
	})

	firstDone := make(chan error, 1)
	go func() {
		firstDone <- hub.dispatchApplication(connection, handlerEnvelope("same", 1))
	}()
	if value := <-started; value != 1 {
		t.Fatalf("first value = %d", value)
	}
	secondDone := make(chan error, 1)
	go func() {
		secondDone <- hub.dispatchApplication(connection, handlerEnvelope("same", 2))
	}()
	select {
	case value := <-started:
		t.Fatalf("second handler started before first completed: %d", value)
	case <-time.After(20 * time.Millisecond):
	}
	close(releaseFirst)
	if err := <-firstDone; err != nil {
		t.Fatalf("first dispatch: %v", err)
	}
	if value := <-started; value != 2 {
		t.Fatalf("second value = %d", value)
	}
	if err := <-secondDone; err != nil {
		t.Fatalf("second dispatch: %v", err)
	}
}

func TestHandlerParallelismPreservesSameKeySerialization(t *testing.T) {
	t.Parallel()

	started := make(chan string, 3)
	releases := map[string]chan struct{}{
		"a": make(chan struct{}),
		"b": make(chan struct{}),
	}
	hub, connection := handlerUnitHub(t, func(hub *Hub) error {
		return OnWithOptions(
			hub,
			"handler.test.v1",
			HandlerOptions[handlerPayload]{
				Parallelism: 2,
				OrderingKey: func(message *handlerPayload) string {
					return message.Key
				},
				Timeout: time.Second,
			},
			func(_ context.Context, _ *Conn, message *handlerPayload) error {
				started <- message.Key
				<-releases[message.Key]
				return nil
			},
		)
	})

	if err := hub.dispatchApplication(connection, handlerEnvelope("a", 1)); err != nil {
		t.Fatalf("dispatch a1: %v", err)
	}
	if err := hub.dispatchApplication(connection, handlerEnvelope("a", 2)); err != nil {
		t.Fatalf("dispatch a2: %v", err)
	}
	if err := hub.dispatchApplication(connection, handlerEnvelope("b", 3)); err != nil {
		t.Fatalf("dispatch b: %v", err)
	}

	observed := map[string]int{}
	for len(observed) < 2 {
		select {
		case key := <-started:
			observed[key]++
		case <-time.After(time.Second):
			t.Fatal("different keys did not run concurrently")
		}
	}
	if observed["a"] != 1 || observed["b"] != 1 {
		t.Fatalf("started = %+v; same key overlapped", observed)
	}
	close(releases["a"])
	select {
	case key := <-started:
		if key != "a" {
			t.Fatalf("next key = %q", key)
		}
	case <-time.After(time.Second):
		t.Fatal("second same-key handler did not start")
	}
	close(releases["b"])
	waitForCondition(t, func() bool {
		return hub.Metrics().ActiveHandlers == 0
	})
}

func TestHandlerPanicIsContainedAndSlotsAreReleased(t *testing.T) {
	t.Parallel()

	var calls atomic.Int32
	hub, connection := handlerUnitHub(t, func(hub *Hub) error {
		return On(hub, "handler.test.v1", func(
			context.Context,
			*Conn,
			*handlerPayload,
		) error {
			if calls.Add(1) == 1 {
				panic("token=secret")
			}
			return nil
		})
	})
	if err := hub.dispatchApplication(connection, handlerEnvelope("a", 1)); err != nil {
		t.Fatalf("panic dispatch: %v", err)
	}
	if err := hub.dispatchApplication(connection, handlerEnvelope("a", 2)); err != nil {
		t.Fatalf("second dispatch: %v", err)
	}
	if calls.Load() != 2 ||
		hub.Metrics().HandlerPanics != 1 ||
		hub.Metrics().ActiveHandlers != 0 {
		t.Fatalf("calls=%d metrics=%+v", calls.Load(), hub.Metrics())
	}
}

func TestHandlerRegistrationAndDecodeFailClosed(t *testing.T) {
	t.Parallel()

	hub, err := NewHub(testLogger(), validHubOptions())
	if err != nil {
		t.Fatalf("NewHub: %v", err)
	}
	handler := func(context.Context, *Conn, *handlerPayload) error { return nil }
	if err := On[handlerPayload](nil, "handler.test.v1", handler); !errors.Is(err, ErrInvalidOptions) {
		t.Fatalf("nil Hub registration error = %v", err)
	}
	if err := On(hub, "", handler); !errors.Is(err, ErrInvalidMessage) {
		t.Fatalf("empty type error = %v", err)
	}
	if err := OnWithOptions(
		hub,
		"handler.test.v1",
		HandlerOptions[handlerPayload]{Parallelism: 2},
		handler,
	); !errors.Is(err, ErrInvalidOptions) {
		t.Fatalf("parallel registration error = %v", err)
	}
	if err := On(hub, "handler.test.v1", handler); err != nil {
		t.Fatalf("On: %v", err)
	}
	if err := On(hub, "handler.test.v1", handler); !errors.Is(err, ErrInvalidMessage) {
		t.Fatalf("duplicate registration error = %v", err)
	}

	hub.status = hubRunning
	hub.runCtx = context.Background()
	connection := newUnitConnection(t, hub, "handler-connection", "user:handler")
	envelope := handlerEnvelope("a", 1)
	envelope.Data = json.RawMessage(`{"unknown":true}`)
	if err := hub.dispatchApplication(connection, envelope); !errors.Is(err, ErrInvalidEnvelope) {
		t.Fatalf("strict decode error = %v", err)
	}
	if err := On(hub, "late.v1", handler); !errors.Is(err, ErrClosed) {
		t.Fatalf("late registration error = %v", err)
	}
}

func TestShutdownReportsNonCompliantHandler(t *testing.T) {
	t.Parallel()

	started := make(chan struct{})
	release := make(chan struct{})
	options := mailboxOptions()
	options.ShutdownTimeout = 50 * time.Millisecond
	hub, err := NewHub(testLogger(), options)
	if err != nil {
		t.Fatalf("NewHub: %v", err)
	}
	if err := On(hub, "handler.test.v1", func(
		context.Context,
		*Conn,
		*handlerPayload,
	) error {
		close(started)
		<-release
		return nil
	}); err != nil {
		t.Fatalf("On: %v", err)
	}
	hub.status = hubRunning
	hub.runCtx, hub.runCancel = context.WithCancel(context.Background())
	connection := newUnitConnection(t, hub, "handler-connection", "user:handler")
	go func() {
		_ = hub.dispatchApplication(connection, handlerEnvelope("a", 1))
	}()
	<-started

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	err = hub.Shutdown(ctx)
	var undrained *UndrainedError
	if !errors.As(err, &undrained) || undrained.Handlers != 1 {
		t.Fatalf("Shutdown error = %v", err)
	}
	close(release)
	waitForCondition(t, func() bool {
		return hub.Metrics().ActiveHandlers == 0
	})
}

func TestHandlerPerConnectionSlotBlocksAnotherHandler(t *testing.T) {
	t.Parallel()

	options := mailboxOptions()
	options.MaxInFlightHandlersPerConnection = 1
	options.MaxInFlightHandlers = 2
	started := make(chan int, 2)
	completed := make(chan struct{}, 2)
	dispatched := make(chan error, 2)
	release := make(chan struct{})
	releaseHandlers := sync.OnceFunc(func() { close(release) })
	t.Cleanup(releaseHandlers)
	hub := registeredHandlerHub(t, options, func(hub *Hub) error {
		return On(hub, "handler.test.v1", func(_ context.Context, _ *Conn, message *handlerPayload) error {
			started <- message.Value
			<-release
			completed <- struct{}{}
			return nil
		})
	})
	connection := newUnitConnection(t, hub, "only-connection", "user:one")
	go func() {
		dispatched <- hub.dispatchApplication(connection, handlerEnvelope("first", 0))
	}()
	select {
	case value := <-started:
		if value != 0 {
			t.Fatalf("first handler value = %d, want 0", value)
		}
	case <-time.After(time.Second):
		t.Fatal("first handler did not start")
	}
	attemptedSecond := make(chan struct{})
	go func() {
		attemptedSecond <- struct{}{}
		dispatched <- hub.dispatchApplication(connection, handlerEnvelope("second", 1))
	}()
	select {
	case <-attemptedSecond:
	case <-time.After(time.Second):
		t.Fatal("second dispatch did not start")
	}
	select {
	case value := <-started:
		t.Fatalf("second handler value %d started before the first released its slot", value)
	case <-time.After(25 * time.Millisecond):
	}

	releaseHandlers()
	select {
	case value := <-started:
		if value != 1 {
			t.Fatalf("second handler value = %d, want 1", value)
		}
	case <-time.After(time.Second):
		t.Fatal("second handler did not start after the first released its slot")
	}
	for range 2 {
		select {
		case <-completed:
		case <-time.After(time.Second):
			t.Fatal("handler did not complete after release")
		}
		select {
		case err := <-dispatched:
			if err != nil {
				t.Errorf("dispatch handler: %v", err)
			}
		case <-time.After(time.Second):
			t.Fatal("dispatch call did not return after handler completion")
		}
	}
}

func TestHandlerGlobalSlotBlocksAnotherConnection(t *testing.T) {
	t.Parallel()

	options := mailboxOptions()
	options.MaxInFlightHandlersPerConnection = 1
	options.MaxInFlightHandlers = 1
	started := make(chan string, 2)
	completed := make(chan struct{}, 2)
	dispatched := make(chan error, 2)
	release := make(chan struct{})
	releaseHandlers := sync.OnceFunc(func() { close(release) })
	t.Cleanup(releaseHandlers)
	hub := registeredHandlerHub(t, options, func(hub *Hub) error {
		return On(hub, "handler.test.v1", func(_ context.Context, connection *Conn, _ *handlerPayload) error {
			started <- connection.ID()
			<-release
			completed <- struct{}{}
			return nil
		})
	})
	connections := [2]*Conn{
		newUnitConnection(t, hub, "first", "user:first"),
		newUnitConnection(t, hub, "second", "user:second"),
	}
	go func() {
		dispatched <- hub.dispatchApplication(connections[0], handlerEnvelope("first", 0))
	}()
	select {
	case connectionID := <-started:
		if connectionID != "first" {
			t.Fatalf("first handler connection = %q, want first", connectionID)
		}
	case <-time.After(time.Second):
		t.Fatal("first handler did not start")
	}
	attemptedSecond := make(chan struct{})
	go func() {
		attemptedSecond <- struct{}{}
		dispatched <- hub.dispatchApplication(connections[1], handlerEnvelope("second", 1))
	}()
	select {
	case <-attemptedSecond:
	case <-time.After(time.Second):
		t.Fatal("second dispatch did not start")
	}
	select {
	case connectionID := <-started:
		t.Fatalf("handler on %q started while the global slot was occupied", connectionID)
	case <-time.After(25 * time.Millisecond):
	}

	releaseHandlers()
	select {
	case connectionID := <-started:
		if connectionID != "second" {
			t.Fatalf("second handler connection = %q, want second", connectionID)
		}
	case <-time.After(time.Second):
		t.Fatal("second handler did not start after the global slot was released")
	}
	for range 2 {
		select {
		case <-completed:
		case <-time.After(time.Second):
			t.Fatal("handler did not complete after release")
		}
		select {
		case err := <-dispatched:
			if err != nil {
				t.Errorf("dispatch handler: %v", err)
			}
		case <-time.After(time.Second):
			t.Fatal("dispatch call did not return after handler completion")
		}
	}
}

func TestCanceledConnectionReleasesSlotWhileWaitingForGlobalCapacity(t *testing.T) {
	options := mailboxOptions()
	options.MaxInFlightHandlersPerConnection = 1
	options.MaxInFlightHandlers = 1
	hub, err := NewHub(testLogger(), options)
	if err != nil {
		t.Fatal(err)
	}
	started := make(chan struct{})
	release := make(chan struct{})
	releaseHandler := sync.OnceFunc(func() { close(release) })
	t.Cleanup(releaseHandler)
	if err := On(hub, "handler.test.v1", func(ctx context.Context, connection *Conn, _ *handlerPayload) error {
		if connection.ID() == "first" {
			close(started)
			select {
			case <-release:
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	hub.status = hubRunning
	hub.runCtx = context.Background()
	first := newUnitConnection(t, hub, "first", "user:first")
	second := newUnitConnection(t, hub, "second", "user:second")

	firstDone := make(chan error, 1)
	go func() { firstDone <- hub.dispatchApplication(first, handlerEnvelope("first", 1)) }()
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("first handler did not acquire the global slot")
	}

	secondDone := make(chan error, 1)
	go func() { secondDone <- hub.dispatchApplication(second, handlerEnvelope("second", 2)) }()
	waitForCondition(t, func() bool { return len(second.handlerSlots) == 1 })
	select {
	case err := <-secondDone:
		t.Fatalf("second dispatch returned before its connection was canceled: %v", err)
	default:
	}

	second.cancel()
	select {
	case err := <-secondDone:
		if !errors.Is(err, ErrShuttingDown) {
			t.Fatalf("second dispatch after cancel = %v; want shutdown rejection", err)
		}
	case <-time.After(time.Second):
		t.Fatal("second dispatch remained blocked after its connection was canceled")
	}
	if len(second.handlerSlots) != 0 {
		t.Fatal("canceled dispatch leaked its per-connection handler slot")
	}

	releaseHandler()
	select {
	case err := <-firstDone:
		if err != nil {
			t.Fatalf("first dispatch = %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("first dispatch did not finish after releasing its handler")
	}
}
