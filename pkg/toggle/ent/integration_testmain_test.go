//go:build integration

package ent_test

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/huynhanx03/go-common/pkg/testutil/postgres"
)

var sharedPostgres *postgres.Container

func TestMain(m *testing.M) {
	startCtx, cancelStart := context.WithTimeout(context.Background(), 3*time.Minute)
	container, err := postgres.Start(startCtx, postgres.Config{})
	cancelStart()
	if err != nil {
		fmt.Fprintf(os.Stderr, "start shared PostgreSQL container: %v\n", err)
		os.Exit(1)
	}
	sharedPostgres = container

	exitCode := m.Run()
	cleanupCtx, cancelCleanup := context.WithTimeout(context.Background(), 30*time.Second)
	if err := sharedPostgres.Close(cleanupCtx); err != nil {
		fmt.Fprintf(os.Stderr, "close shared PostgreSQL container: %v\n", err)
		if exitCode == 0 {
			exitCode = 1
		}
	}
	cancelCleanup()
	os.Exit(exitCode)
}
