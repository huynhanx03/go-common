//go:build integration

// Package containers provides lifecycle-managed Testcontainers for Go integration tests.
//
// Use the ForTest helpers for per-test resources. Use New constructors when a
// suite owns the resource lifetime, such as a container shared by tests in one
// package's TestMain. Containers cannot be shared across Go package processes.
package containers
