package timer

import (
	"errors"
	"sync"
	"testing"
	"time"
)

func TestNewCachedTimerRejectsNonPositiveStep(t *testing.T) {
	t.Parallel()

	for _, step := range []time.Duration{0, -time.Nanosecond} {
		if _, err := NewCachedTimer(step); !errors.Is(err, ErrInvalidStep) {
			t.Fatalf("NewCachedTimer(%s) error = %v", step, err)
		}
	}
}

func TestSystemTimerReturnsCurrentUnixNanoseconds(t *testing.T) {
	t.Parallel()

	before := time.Now().UnixNano()
	got := (SystemTimer{}).Now()
	after := time.Now().UnixNano()
	if got < before || got > after {
		t.Fatalf("SystemTimer.Now() = %d; want timestamp in [%d, %d]", got, before, after)
	}
}

func TestCachedTimerStalenessAndConcurrentStopAreBounded(t *testing.T) {
	t.Parallel()

	step := 5 * time.Millisecond
	timer, err := NewCachedTimer(step)
	if err != nil {
		t.Fatalf("NewCachedTimer: %v", err)
	}
	initial := timer.Now()
	ticker := time.NewTicker(step)
	defer ticker.Stop()
	deadline := time.NewTimer(time.Second)
	defer deadline.Stop()
	for timer.Now() == initial {
		select {
		case <-ticker.C:
		case <-deadline.C:
			t.Fatal("cached time did not advance on a ticker interval")
		}
	}
	now := time.Now()
	cached := time.Unix(0, timer.Now())
	if staleness := now.Sub(cached); staleness < 0 || staleness > 4*step {
		t.Fatalf("cached time staleness = %s", staleness)
	}

	var wait sync.WaitGroup
	for range 32 {
		wait.Add(1)
		go func() {
			defer wait.Done()
			timer.Stop()
		}()
	}
	wait.Wait()
	timer.Stop()
}
