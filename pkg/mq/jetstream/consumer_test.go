package jetstream

import (
	"errors"
	"testing"
	"time"
)

func TestConsumerConfigRequiresBoundedPullAndRetryPolicy(t *testing.T) {
	valid := ConsumerConfig{Stream: "JOBS", Durable: "worker", Workers: 4, QueueCapacity: 8, BatchSize: 4, FetchWait: time.Second, RetryDelay: time.Second, ProgressInterval: time.Second}
	if err := valid.Validate(); err != nil {
		t.Fatalf("valid config rejected: %v", err)
	}
	invalid := []ConsumerConfig{
		{},
		{Stream: "JOBS", Durable: "worker", Workers: 1, QueueCapacity: 1, BatchSize: 3, FetchWait: time.Second, RetryDelay: time.Second, ProgressInterval: time.Second},
		{Stream: "JOBS", Durable: "worker", Workers: 1, QueueCapacity: 1, BatchSize: 1, FetchWait: 0, RetryDelay: time.Second, ProgressInterval: time.Second},
		{Stream: "JOBS", Durable: "worker", Workers: 1, QueueCapacity: 1, BatchSize: 1, FetchWait: time.Second, BatchWait: -time.Millisecond, RetryDelay: time.Second, ProgressInterval: time.Second},
	}
	for _, config := range invalid {
		if !errors.Is(config.Validate(), ErrInvalidConfig) {
			t.Fatalf("expected invalid config error: %#v", config)
		}
	}
}
