//go:build integration

package dockerhost

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"sync"
)

var configureOnce sync.Once

// Ensure resolves the active Docker CLI context when DOCKER_HOST is unset.
func Ensure(ctx context.Context) {
	configureOnce.Do(func() {
		if os.Getenv("DOCKER_HOST") != "" {
			return
		}

		output, err := exec.CommandContext(ctx, "docker", "context", "inspect", "--format", "{{.Endpoints.docker.Host}}").Output()
		if err != nil {
			return
		}
		if host := strings.TrimSpace(string(output)); host != "" {
			_ = os.Setenv("DOCKER_HOST", host)
		}
	})
}
