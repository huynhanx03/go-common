//go:build integration

package containers

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/huynhanx03/go-common/pkg/testutil/internal/dockerhost"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/network"
	"github.com/testcontainers/testcontainers-go/wait"
)

// EtcdCluster controls an isolated one- or three-member etcd cluster.
type EtcdCluster struct {
	network         *testcontainers.DockerNetwork
	networkCloser   *closeAction
	containers      []testcontainers.Container
	containerCloses []*closeAction
	endpoints       []string
	lifecycle       *lifecycle
}

// NewEtcdCluster starts an isolated etcd cluster owned by the caller.
func NewEtcdCluster(ctx context.Context, members int) (_ *EtcdCluster, retErr error) {
	if members != 1 && members != 3 {
		return nil, fmt.Errorf("etcd cluster member count %d is unsupported", members)
	}
	dockerhost.Ensure(ctx)
	dockerNetwork, err := network.New(ctx)
	if err != nil {
		return nil, fmt.Errorf("create etcd network: %w", err)
	}

	cluster := &EtcdCluster{
		network:       dockerNetwork,
		networkCloser: newCloseAction(dockerNetwork.Remove),
		endpoints:     make([]string, members),
	}
	cluster.lifecycle = newLifecycle(cluster.closeResources)
	started := false
	defer func() {
		if !started {
			if err := cleanupFailedResource(cluster.Close); err != nil {
				retErr = errors.Join(retErr, fmt.Errorf("clean up partial etcd cluster: %w", err))
			}
		}
	}()

	initialCluster := make([]string, members)
	for i := range members {
		initialCluster[i] = fmt.Sprintf("node%d=http://node%d:2380", i, i)
	}
	clusterValue := strings.Join(initialCluster, ",")
	for i := range members {
		name := fmt.Sprintf("node%d", i)
		container, err := testcontainers.Run(ctx, EtcdImage,
			network.WithNetwork([]string{name}, dockerNetwork),
			testcontainers.WithExposedPorts("2379/tcp"),
			testcontainers.WithCmd(
				"/usr/local/bin/etcd",
				"--name="+name,
				"--data-dir=/etcd-data",
				"--listen-peer-urls=http://0.0.0.0:2380",
				"--initial-advertise-peer-urls=http://"+name+":2380",
				"--listen-client-urls=http://0.0.0.0:2379",
				"--advertise-client-urls=http://"+name+":2379",
				"--initial-cluster="+clusterValue,
				"--initial-cluster-state=new",
				"--initial-cluster-token="+dockerNetwork.Name,
			),
			testcontainers.WithWaitStrategy(wait.ForListeningPort("2379/tcp").WithStartupTimeout(2*time.Minute)),
		)
		if err != nil {
			return nil, fmt.Errorf("start etcd member %d: %w", i, err)
		}
		cluster.containers = append(cluster.containers, container)
		cluster.containerCloses = append(cluster.containerCloses, newCloseAction(terminateContainer(container)))
		cluster.endpoints[i], err = container.Endpoint(ctx, "")
		if err != nil {
			return nil, fmt.Errorf("get etcd member %d endpoint: %w", i, err)
		}
	}
	if err := waitForEtcdCluster(ctx, cluster.endpoints); err != nil {
		return nil, fmt.Errorf("wait for etcd cluster readiness: %w", err)
	}

	started = true
	return cluster, nil
}

// Endpoints returns the client endpoints in member order.
func (cluster *EtcdCluster) Endpoints() []string {
	return append([]string(nil), cluster.endpoints...)
}

// StopMember stops one cluster member without removing its persistent data.
func (cluster *EtcdCluster) StopMember(ctx context.Context, member int) error {
	if member < 0 || member >= len(cluster.containers) {
		return fmt.Errorf("etcd member index %d is out of range", member)
	}
	stopTimeout := 10 * time.Second
	return cluster.containers[member].Stop(ctx, &stopTimeout)
}

// StartMember restarts one previously stopped cluster member.
func (cluster *EtcdCluster) StartMember(ctx context.Context, member int) error {
	if member < 0 || member >= len(cluster.containers) {
		return fmt.Errorf("etcd member index %d is out of range", member)
	}
	return cluster.containers[member].Start(ctx)
}

// Close terminates all cluster members and removes their network.
func (cluster *EtcdCluster) Close(ctx context.Context) error { return cluster.lifecycle.Close(ctx) }

func (cluster *EtcdCluster) closeResources(ctx context.Context) error {
	closers := make([]func(context.Context) error, 0, len(cluster.containerCloses)+1)
	if cluster.networkCloser != nil {
		closers = append(closers, cluster.networkCloser.Close)
	}
	for _, closeAction := range cluster.containerCloses {
		closers = append(closers, closeAction.Close)
	}
	return closeReverse(ctx, closers...)
}

// EtcdClusterForTest starts etcd and closes it at test cleanup.
func EtcdClusterForTest(t testing.TB, members int) *EtcdCluster {
	return forTest(t, "etcd cluster", 4*time.Minute, func(ctx context.Context) (*EtcdCluster, error) {
		return NewEtcdCluster(ctx, members)
	})
}

// Deprecated: use EtcdClusterForTest.
func StartEtcd(t testing.TB, members int) *EtcdCluster {
	t.Helper()
	return EtcdClusterForTest(t, members)
}

func waitForEtcdCluster(ctx context.Context, endpoints []string) error {
	client := &http.Client{Timeout: time.Second}
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		ready := true
		for _, endpoint := range endpoints {
			request, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+endpoint+"/health", nil)
			if err != nil {
				return fmt.Errorf("create health request: %w", err)
			}
			response, err := client.Do(request)
			if err != nil {
				ready = false
				break
			}
			_ = response.Body.Close()
			if response.StatusCode != http.StatusOK {
				ready = false
				break
			}
		}
		if ready {
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("cluster did not become ready: %w", ctx.Err())
		case <-ticker.C:
		}
	}
}
