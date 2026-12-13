# JetStream

`pkg/mq/jetstream` adapts NATS JetStream to the shared message and outbox
contracts. One `Client` owns the NATS connection. Application processes bind
to streams and durable pull consumers that infrastructure has already created;
the package never creates or changes broker resources.

```go
client, err := jetstream.NewClient(jetstream.Config{
	URLs: []string{"nats://nats:4222"},
	Name: "judgify-worker",
})
if err != nil {
	return err
}

worker, err := client.Consume(ctx, jetstream.ConsumerConfig{
	Stream: "JUDGIFY_JOBS", Durable: "judge-worker",
	Workers: 8, QueueCapacity: 64, BatchSize: 32,
	FetchWait: time.Second, BatchWait: 5 * time.Millisecond,
	RetryDelay: time.Second,
	ProgressInterval: 10 * time.Second,
}, handle, deadLetter)
```

Publish waits for JetStream's `PubAck`. The message ID is sent as `Nats-Msg-Id`
so outbox retries can deduplicate within the stream's configured duplicate
window. Consumers use explicit acknowledgments: successful handling is
acknowledged only after the handler returns; retries use delayed NAK; dead-letter
handling must durably publish before the original is acknowledged.

The continuous pull iterator uses one long-lived subscription and bounds
messages buffered in this process. `BatchWait` limits the added delay when
gathering a batch. Configure `MaxAckPending` on the durable consumer to match
the workload, and keep `ProgressInterval` below its `AckWait`. The DB remains
the authority for job leases, retry budgets, and idempotency. JetStream provides at-least-once
 delivery, not exactly-once execution.
