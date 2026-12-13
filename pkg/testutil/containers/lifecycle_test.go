//go:build integration

package containers

import (
	"context"
	"errors"
	"reflect"
	"testing"
)

func TestLifecycleCloseRunsOnce(t *testing.T) {
	calls := 0
	lifecycle := newLifecycle(func(context.Context) error {
		calls++
		return nil
	})

	if err := lifecycle.Close(context.Background()); err != nil {
		t.Fatalf("first close: %v", err)
	}
	if err := lifecycle.Close(context.Background()); err != nil {
		t.Fatalf("second close: %v", err)
	}
	if calls != 1 {
		t.Fatalf("close calls = %d, want 1", calls)
	}
}

func TestLifecycleRetriesFailedClose(t *testing.T) {
	calls := 0
	wantErr := errors.New("first close failed")
	lifecycle := newLifecycle(func(context.Context) error {
		calls++
		if calls == 1 {
			return wantErr
		}
		return nil
	})

	if err := lifecycle.Close(context.Background()); !errors.Is(err, wantErr) {
		t.Fatalf("first close error = %v, want %v", err, wantErr)
	}
	if err := lifecycle.Close(context.Background()); err != nil {
		t.Fatalf("retry close: %v", err)
	}
	if err := lifecycle.Close(context.Background()); err != nil {
		t.Fatalf("close after success: %v", err)
	}
	if calls != 2 {
		t.Fatalf("close calls = %d, want 2", calls)
	}
}

func TestCloseReverseContinuesAfterError(t *testing.T) {
	var closed []string
	wantErr := errors.New("close failed")
	err := closeReverse(context.Background(),
		func(context.Context) error {
			closed = append(closed, "first")
			return nil
		},
		func(context.Context) error {
			closed = append(closed, "second")
			return wantErr
		},
		func(context.Context) error {
			closed = append(closed, "third")
			return nil
		},
	)

	if !errors.Is(err, wantErr) {
		t.Fatalf("close error = %v, want wrapped %v", err, wantErr)
	}
	if want := []string{"third", "second", "first"}; !reflect.DeepEqual(closed, want) {
		t.Fatalf("close order = %v, want %v", closed, want)
	}
}
