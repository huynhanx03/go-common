//go:build integration

package containers

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/huynhanx03/go-common/pkg/testutil/internal/dockerhost"
	"github.com/redis/go-redis/v9"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/network"
	"github.com/testcontainers/testcontainers-go/wait"
)

const redisClusterNodeCount = 3

// RedisCluster owns the containers and client for a three-master Redis Cluster.
type RedisCluster struct {
	network         *testcontainers.DockerNetwork
	networkCloser   *closeAction
	containers      []testcontainers.Container
	containerCloses []*closeAction
	client          *redis.ClusterClient
	clientCloser    *closeAction
	lifecycle       *lifecycle
}

// NewRedisCluster starts a three-master Redis Cluster owned by the caller.
func NewRedisCluster(ctx context.Context) (_ *RedisCluster, retErr error) {
	dockerhost.Ensure(ctx)
	dockerNetwork, err := network.New(ctx)
	if err != nil {
		return nil, fmt.Errorf("create Redis Cluster network: %w", err)
	}

	cluster := &RedisCluster{
		network:       dockerNetwork,
		networkCloser: newCloseAction(dockerNetwork.Remove),
	}
	cluster.lifecycle = newLifecycle(cluster.closeResources)
	started := false
	defer func() {
		if !started {
			if err := cleanupFailedResource(cluster.Close); err != nil {
				retErr = errors.Join(retErr, fmt.Errorf("clean up partial Redis Cluster: %w", err))
			}
		}
	}()

	addresses := make([]string, redisClusterNodeCount)
	internalAddresses := make(map[string]string, redisClusterNodeCount)
	for i := range redisClusterNodeCount {
		alias := fmt.Sprintf("redis-node-%d", i)
		container, err := testcontainers.Run(ctx, RedisImage,
			network.WithNetwork([]string{alias}, dockerNetwork),
			testcontainers.WithExposedPorts("6379/tcp"),
			testcontainers.WithCmd(
				"redis-server", "--bind", "0.0.0.0", "--protected-mode", "no",
				"--port", "6379", "--cluster-enabled", "yes",
				"--cluster-config-file", "nodes.conf", "--cluster-node-timeout", "5000",
				"--appendonly", "no",
			),
			testcontainers.WithWaitStrategy(wait.ForLog("Ready to accept connections").WithStartupTimeout(90*time.Second)),
		)
		if err != nil {
			return nil, fmt.Errorf("start Redis Cluster node %d: %w", i, err)
		}
		cluster.containers = append(cluster.containers, container)
		cluster.containerCloses = append(cluster.containerCloses, newCloseAction(terminateContainer(container)))

		addresses[i], err = container.Endpoint(ctx, "")
		if err != nil {
			return nil, fmt.Errorf("get Redis Cluster node %d endpoint: %w", i, err)
		}
		inspect, err := container.Inspect(ctx)
		if err != nil {
			return nil, fmt.Errorf("inspect Redis Cluster node %d: %w", i, err)
		}
		internalIP := inspect.NetworkSettings.Networks[dockerNetwork.Name].IPAddress
		_, port, err := net.SplitHostPort(addresses[i])
		if err != nil {
			return nil, fmt.Errorf("parse Redis Cluster endpoint %q: %w", addresses[i], err)
		}
		internalAddresses[net.JoinHostPort(internalIP.String(), "6379")] = net.JoinHostPort(hostname(addresses[i]), port)
	}

	createCommand := []string{"redis-cli", "--cluster", "create"}
	for i := range redisClusterNodeCount {
		createCommand = append(createCommand, fmt.Sprintf("redis-node-%d:6379", i))
	}
	createCommand = append(createCommand, "--cluster-replicas", "0", "--cluster-yes")
	exitCode, output, err := cluster.containers[0].Exec(ctx, createCommand)
	if err != nil {
		return nil, fmt.Errorf("create Redis Cluster: %w", err)
	}
	clusterOutput, err := io.ReadAll(output)
	if err != nil {
		return nil, fmt.Errorf("read Redis Cluster creation output: %w", err)
	}
	if exitCode != 0 {
		return nil, fmt.Errorf("create Redis Cluster exited with %d: %s", exitCode, strings.TrimSpace(string(clusterOutput)))
	}

	bootstrap := redis.NewClient(&redis.Options{Addr: addresses[0]})
	defer bootstrap.Close()
	if err := waitForRedisCluster(ctx, addresses); err != nil {
		return nil, fmt.Errorf("wait for Redis Cluster readiness: %w", err)
	}
	slots, err := bootstrap.ClusterSlots(ctx).Result()
	if err != nil {
		return nil, fmt.Errorf("read Redis Cluster slots: %w", err)
	}
	for slotIndex := range slots {
		for nodeIndex := range slots[slotIndex].Nodes {
			originalAddress := slots[slotIndex].Nodes[nodeIndex].Addr
			mappedAddress, ok := internalAddresses[originalAddress]
			if !ok {
				return nil, fmt.Errorf("Redis Cluster advertised unmapped node address %q", originalAddress)
			}
			slots[slotIndex].Nodes[nodeIndex].Addr = mappedAddress
		}
	}

	cluster.client = redis.NewClusterClient(&redis.ClusterOptions{
		Addrs: addresses,
		ClusterSlots: func(context.Context) ([]redis.ClusterSlot, error) {
			mappedSlots := make([]redis.ClusterSlot, len(slots))
			for i, slot := range slots {
				mappedSlots[i] = slot
				mappedSlots[i].Nodes = append([]redis.ClusterNode(nil), slot.Nodes...)
			}
			return mappedSlots, nil
		},
	})
	cluster.clientCloser = newCloseAction(func(context.Context) error { return cluster.client.Close() })
	if err := cluster.client.Ping(ctx).Err(); err != nil {
		return nil, fmt.Errorf("connect to Redis Cluster: %w", err)
	}

	started = true
	return cluster, nil
}

// Client returns the Redis Cluster client owned by this resource.
func (cluster *RedisCluster) Client() *redis.ClusterClient { return cluster.client }

// Close closes the client, containers, and network.
func (cluster *RedisCluster) Close(ctx context.Context) error { return cluster.lifecycle.Close(ctx) }

func (cluster *RedisCluster) closeResources(ctx context.Context) error {
	closers := make([]func(context.Context) error, 0, len(cluster.containerCloses)+2)
	if cluster.networkCloser != nil {
		closers = append(closers, cluster.networkCloser.Close)
	}
	for _, closeAction := range cluster.containerCloses {
		closers = append(closers, closeAction.Close)
	}
	if cluster.clientCloser != nil {
		closers = append(closers, cluster.clientCloser.Close)
	}
	return closeReverse(ctx, closers...)
}

// RedisClusterForTest starts Redis Cluster and closes it at test cleanup.
func RedisClusterForTest(t testing.TB) *RedisCluster {
	return forTest(t, "Redis Cluster", 4*time.Minute, NewRedisCluster)
}

// Deprecated: use RedisClusterForTest.
func StartRedisCluster(t testing.TB) *redis.ClusterClient {
	t.Helper()
	return RedisClusterForTest(t).Client()
}

func waitForRedisCluster(ctx context.Context, addresses []string) error {
	clients := make([]*redis.Client, len(addresses))
	for i, address := range addresses {
		clients[i] = redis.NewClient(&redis.Options{Addr: address})
		defer clients[i].Close()
	}

	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()

	for {
		allReady := true
		var lastInfo string
		var lastErr error
		for _, client := range clients {
			info, err := client.ClusterInfo(ctx).Result()
			lastInfo, lastErr = info, err
			if err != nil || !strings.Contains(info, "cluster_state:ok") || !strings.Contains(info, "cluster_size:3") {
				allReady = false
			}
		}
		if allReady {
			return nil
		}
		select {
		case <-ctx.Done():
			if lastErr != nil {
				return fmt.Errorf("cluster did not become ready: %w", lastErr)
			}
			return fmt.Errorf("cluster did not become ready before deadline; last info: %s", strings.TrimSpace(lastInfo))
		case <-ticker.C:
		}
	}
}

func hostname(address string) string {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return address
	}
	return host
}
