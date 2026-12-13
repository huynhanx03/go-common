package jetstream

import "time"

const (
	maximumHeaders       = 64
	maximumHeaderValue   = 4096
	maximumHeadersBytes  = 16 << 10
	maximumMessageKey    = 4096
	maximumSubjectLength = 1024
	maximumBatchSize     = 10_000
	maximumWorkers       = 1024
	maximumQueueSize     = 1_000_000
	defaultPullRetryWait = 100 * time.Millisecond
)
