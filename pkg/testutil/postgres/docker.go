//go:build integration

package postgres

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"testing"
)

func configureDockerHost(t testing.TB, ctx context.Context) {
	t.Helper()
	if host := dockerContextHost(ctx); host != "" {
		t.Setenv("DOCKER_HOST", host)
	}
}

func configureDockerHostForProcess(ctx context.Context) {
	if host := dockerContextHost(ctx); host != "" {
		_ = os.Setenv("DOCKER_HOST", host)
	}
}

func dockerContextHost(ctx context.Context) string {
	if os.Getenv("DOCKER_HOST") != "" {
		return ""
	}
	output, err := exec.CommandContext(ctx, "docker", "context", "inspect", "--format", "{{.Endpoints.docker.Host}}").Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(output))
}
