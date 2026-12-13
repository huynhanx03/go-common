# Integration test containers

Install the package in a Go service:

```sh
go get github.com/huynhanx03/go-common/pkg/testutil/containers
```

Run integration tests with the `integration` build tag:

```sh
go test -tags=integration ./...
```

Use a per-test helper when each test needs isolated state:

```go
package repository_test

import (
	"database/sql"
	"testing"

	"github.com/huynhanx03/go-common/pkg/testutil/containers"
)

func TestRepository(t *testing.T) {
	postgres := containers.PostgresForTest(t)
	db, err := sql.Open("postgres", postgres.ConnectionString())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
}
```

Use a constructor when a test suite owns the container lifetime. Create a schema
per test to isolate tests while reusing the container within that package:

```go
package repository_test

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/huynhanx03/go-common/pkg/testutil/containers"
)

var postgres *containers.PostgresServer

func TestMain(m *testing.M) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	var err error
	postgres, err = containers.NewPostgres(ctx, containers.PostgresConfig{})
	cancel()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}

	code := m.Run()
	ctx, cancel = context.WithTimeout(context.Background(), 30*time.Second)
	if err := postgres.Close(ctx); err != nil {
		fmt.Fprintln(os.Stderr, err)
		code = 1
	}
	cancel()
	os.Exit(code)
}

func TestRepository(t *testing.T) {
	dsn := postgres.SchemaForTest(t)
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
}
```

Each Go package runs in its own test process, so a `TestMain` container is shared
only by tests in that package. Set `DOCKER_HOST` explicitly when the Docker
daemon is not reachable through the active Docker CLI context. The helper resolves
that context once when `DOCKER_HOST` is unset.

Available resources are `PostgresServer`, `RedisServer`, `NATSServer`,
`TemporalServer`, `EtcdCluster`, and `RedisCluster`. Each exposes a `Close`
method. Per-test helpers register bounded cleanup automatically; constructors
leave cleanup to the caller.

## Choosing PostgreSQL isolation

Use `PostgresForTest(t)` when one test needs a fully disposable server. Use
`NewPostgres` from `TestMain` when a package has many database tests and can
isolate each test's state on the shared server.

`SchemaForTest(t)` creates a schema and returns a connection URL with that
schema in `search_path`. It isolates unqualified tables and other schema-scoped
objects. It does not run service migrations or isolate database-wide objects,
objects explicitly placed in `public`, roles, or extensions. Use a fresh
service-owned database and run the service's real migrator when a test must
verify the migrated application schema.

For a service-level integration or browser E2E run, start one disposable
database for the run, apply the complete production migration chain once, and
then execute the suite against that database. Keep mutable test data unique or
clean it up through the service boundary. Do not put service migration files or
migration policy in this shared container package.
