package testutils

import (
	"context"
	"fmt"
	"time"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/etcd"
	"go.etcd.io/etcd/client/v3"
)

type EtcdContainer struct {
	container *etcd.EtcdContainer
	client    *clientv3.Client
	endpoint  string
}

func StartEtcdContainer(ctx context.Context) (*EtcdContainer, error) {
	container, err := etcd.Run(ctx,
		"bitnami/etcd:3.5",
		etcd.WithClusterToken("new"),
	)
	if err != nil {
		return nil, fmt.Errorf("failed to start etcd container: %w", err)
	}

	endpoint, err := container.ClientEndpoint(ctx)
	if err != nil {
		container.Terminate(ctx)
		return nil, fmt.Errorf("failed to get etcd endpoint: %w", err)
	}

	client, err := clientv3.New(clientv3.Config{
		Endpoints:   []string{endpoint},
		DialTimeout: 5 * time.Second,
	})
	if err != nil {
		container.Terminate(ctx)
		return nil, fmt.Errorf("failed to create etcd client: %w", err)
	}

	return &EtcdContainer{
		container: container,
		client:    client,
		endpoint:  endpoint,
	}, nil
}

func (e *EtcdContainer) Client() *clientv3.Client {
	return e.client
}

func (e *EtcdContainer) Endpoint() string {
	return e.endpoint
}

func (e *EtcdContainer) Put(ctx context.Context, key, value string) error {
	_, err := e.client.Put(ctx, key, value)
	return err
}

func (e *EtcdContainer) Get(ctx context.Context, key string) (string, error) {
	resp, err := e.client.Get(ctx, key)
	if err != nil {
		return "", err
	}
	if len(resp.Kvs) == 0 {
		return "", fmt.Errorf("key not found: %s", key)
	}
	return string(resp.Kvs[0].Value), nil
}

func (e *EtcdContainer) Delete(ctx context.Context, key string) error {
	_, err := e.client.Delete(ctx, key)
	return err
}

func (e *EtcdContainer) WaitForReady(ctx context.Context) error {
	return Retry(ctx, func() error {
		_, err := e.client.Status(ctx, e.endpoint)
		return err
	}, 10, 500*time.Millisecond)
}

func (e *EtcdContainer) Terminate(ctx context.Context) error {
	if e.client != nil {
		e.client.Close()
	}
	if e.container != nil {
		return e.container.Terminate(ctx)
	}
	return nil
}

func WithEtcdClusterToken(token string) testcontainers.CustomizeRequestOption {
	return func(req *testcontainers.GenericContainerRequest) {
		req.Env["ETCD_CLUSTER_TOKEN"] = token
	}
}
