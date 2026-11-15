package containers

import "github.com/huynhanx03/go-common/pkg/testutil/postgres"

const (
	PostgresImage = postgres.Image
	RedisImage    = "redis:8.10.2"
	TemporalImage = "temporalio/temporal:1.10.0"
	EtcdImage     = "quay.io/coreos/etcd:v3.6.16"
)
