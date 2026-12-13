package request

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestFanoutIsBoundedAndOrdered(t *testing.T) {
	t.Parallel()

	var active atomic.Int32
	var maximum atomic.Int32
	var started atomic.Int32
	startGate := make(chan struct{})
	tasks := make([]func(context.Context) (int, error), 20)
	for index := range tasks {
		index := index
		tasks[index] = func(ctx context.Context) (int, error) {
			current := active.Add(1)
			for {
				observed := maximum.Load()
				if current <= observed || maximum.CompareAndSwap(observed, current) {
					break
				}
			}
			if started.Add(1) == 3 {
				close(startGate)
			}
			select {
			case <-startGate:
			case <-ctx.Done():
				active.Add(-1)
				return 0, ctx.Err()
			}
			active.Add(-1)
			return index, nil
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	results, err := Fanout(ctx, FanoutOptions{
		MaxConcurrency: 3,
		Mode:           FanoutAll,
	}, tasks...)
	if err != nil {
		t.Fatalf("Fanout: %v", err)
	}
	if maximum.Load() != 3 {
		t.Fatalf("max concurrency = %d, want exactly 3 workers", maximum.Load())
	}
	for index, result := range results {
		if !result.Started || result.Err != nil || result.Value != index {
			t.Fatalf("result[%d] = %+v", index, result)
		}
	}
}

func TestFanoutContainsPanics(t *testing.T) {
	t.Parallel()

	tasks := []func(context.Context) (int, error){
		func(context.Context) (int, error) { return 1, nil },
		func(context.Context) (int, error) { panic("token=secret") },
	}
	results, err := Fanout(context.Background(), FanoutOptions{
		MaxConcurrency: 2,
		Mode:           FanoutAll,
	}, tasks...)
	if err != nil {
		t.Fatalf("Fanout all: %v", err)
	}
	if !errors.Is(results[1].Err, ErrTaskPanic) {
		t.Fatalf("panic result = %+v", results[1])
	}
	if strings.Contains(results[1].Err.Error(), "token=secret") {
		t.Fatalf("panic value leaked through error: %v", results[1].Err)
	}
}

func TestFanoutFirstErrorCancelsSiblings(t *testing.T) {
	t.Parallel()

	failure := errors.New("failed")
	var started atomic.Int32
	allStarted := make(chan struct{})
	signalStarted := func() {
		if started.Add(1) == 3 {
			close(allStarted)
		}
	}
	tasks := []func(context.Context) (int, error){
		func(ctx context.Context) (int, error) {
			signalStarted()
			select {
			case <-allStarted:
				return 0, failure
			case <-ctx.Done():
				return 0, ctx.Err()
			}
		},
		func(ctx context.Context) (int, error) {
			signalStarted()
			<-ctx.Done()
			return 0, ctx.Err()
		},
		func(ctx context.Context) (int, error) {
			signalStarted()
			<-ctx.Done()
			return 0, ctx.Err()
		},
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	results, err := Fanout(ctx, FanoutOptions{
		MaxConcurrency: 3,
		Mode:           FanoutFirstError,
	}, tasks...)
	if !errors.Is(err, failure) {
		t.Fatalf("Fanout error = %v, want first failure", err)
	}
	if len(results) != 3 {
		t.Fatalf("results = %d, want 3", len(results))
	}
}

func TestFanoutValidatesOptions(t *testing.T) {
	t.Parallel()

	task := func(context.Context) (int, error) { return 1, nil }
	for _, options := range []FanoutOptions{
		{},
		{MaxConcurrency: -1, Mode: FanoutAll},
		{MaxConcurrency: 1, Mode: FanoutMode(99)},
	} {
		if _, err := Fanout(context.Background(), options, task); !errors.Is(err, ErrInvalidFanout) {
			t.Fatalf("Fanout(%+v) error = %v", options, err)
		}
	}
}
