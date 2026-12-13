package jetstream

import (
	"testing"
	"time"
)

func TestNewClientRejectsMissingOrInvalidConnectionConfiguration(t *testing.T) {
	for name, config := range map[string]Config{
		"missing URLs":    {Name: "test"},
		"missing name":    {URLs: []string{"nats://localhost:4222"}},
		"invalid URL":     {URLs: []string{"not-a-url"}, Name: "test"},
		"invalid timeout": {URLs: []string{"nats://localhost:4222"}, Name: "test", ConnectTimeout: -time.Second},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := NewClient(config); err == nil {
				t.Fatal("expected invalid configuration error")
			}
		})
	}
}
