package timer

import (
	"testing"
	"time"
)

func TestDurationConversions(t *testing.T) {
	if got := ToDuration(3); got != 3*time.Second {
		t.Fatalf("ToDuration(3) = %s; want %s", got, 3*time.Second)
	}
	if got := ToDurationMs(int32(250)); got != 250*time.Millisecond {
		t.Fatalf("ToDurationMs(250) = %s; want %s", got, 250*time.Millisecond)
	}
}

func TestJitterDuration(t *testing.T) {
	tests := []struct {
		name     string
		duration time.Duration
		fraction float64
		sample   float64
		want     time.Duration
	}{
		{name: "minimum jitter", duration: 10 * time.Second, fraction: 0.1, sample: 0, want: 9 * time.Second},
		{name: "no jitter", duration: 10 * time.Second, fraction: 0.1, sample: 0.5, want: 10 * time.Second},
		{name: "maximum jitter", duration: 10 * time.Second, fraction: 0.1, sample: 1, want: 11 * time.Second},
		{name: "disabled", duration: 10 * time.Second, fraction: 0, sample: 0.25, want: 10 * time.Second},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := JitterDuration(test.duration, test.fraction, test.sample); got != test.want {
				t.Fatalf("JitterDuration() = %v, want %v", got, test.want)
			}
		})
	}
}

func TestJitterDurationRangeInterpolatesBetweenAsymmetricBounds(t *testing.T) {
	tests := []struct {
		name   string
		sample float64
		want   time.Duration
	}{
		{name: "lower bound", sample: 0, want: 9 * time.Second},
		{name: "midpoint", sample: 0.5, want: 11 * time.Second},
		{name: "upper bound", sample: 1, want: 13 * time.Second},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := JitterDurationRange(10*time.Second, 0.1, 0.3, test.sample); got != test.want {
				t.Fatalf("JitterDurationRange() = %v, want %v", got, test.want)
			}
		})
	}
}
