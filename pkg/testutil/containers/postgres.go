//go:build integration

package containers

import (
	"testing"

	"github.com/huynhanx03/go-common/pkg/testutil/postgres"
)

// StartPostgres starts an isolated PostgreSQL container for an integration
// test and terminates it during cleanup. The returned DSN is local to the test.
func StartPostgres(t testing.TB) string {
	return postgres.StartForTest(t)
}
