package testutils

import (
	"context"
	"fmt"
	"time"

	"github.com/hashicorp/consul/api"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/consul"
)

type ConsulContainer struct {
	container *consul.ConsulContainer
	client    *api.Client
	endpoint  string
}

func StartConsulContainer(ctx context.Context) (*ConsulContainer, error) {
	container, err := consul.Run(ctx,
		"hashicorp/consul:1.18",
	)
	if err != nil {
		return nil, fmt.Errorf("failed to start consul container: %w", err)
	}

	endpoint, err := container.ApiEndpoint(ctx)
	if err != nil {
		container.Terminate(ctx)
		return nil, fmt.Errorf("failed to get consul endpoint: %w", err)
	}

	config := api.DefaultConfig()
	config.Address = endpoint
	client, err := api.NewClient(config)
	if err != nil {
		container.Terminate(ctx)
		return nil, fmt.Errorf("failed to create consul client: %w", err)
	}

	return &ConsulContainer{
		container: container,
		client:    client,
		endpoint:  endpoint,
	}, nil
}

func (c *ConsulContainer) Client() *api.Client {
	return c.client
}

func (c *ConsulContainer) Endpoint() string {
	return c.endpoint
}

func (c *ConsulContainer) RegisterService(ctx context.Context, name, id, address string, port int, tags []string) error {
	registration := &api.AgentServiceRegistration{
		ID:      id,
		Name:    name,
		Address: address,
		Port:    port,
		Tags:    tags,
		Check: &api.AgentServiceCheck{
			HTTP:     fmt.Sprintf("http://%s:%d/health", address, port),
			Interval: "10s",
			Timeout:  "5s",
		},
	}
	return c.client.Agent().ServiceRegister(registration)
}

func (c *ConsulContainer) DeregisterService(ctx context.Context, id string) error {
	return c.client.Agent().ServiceDeregister(id)
}

func (c *ConsulContainer) GetService(ctx context.Context, name string) ([]*api.ServiceEntry, error) {
	entries, _, err := c.client.Health().Service(name, "", false, nil)
	return entries, err
}

func (c *ConsulContainer) WaitForReady(ctx context.Context) error {
	return Retry(ctx, func() error {
		leader, err := c.client.Status().Leader()
		if err != nil {
			return err
		}
		if leader == "" {
			return fmt.Errorf("consul leader not elected")
		}
		return nil
	}, 10, 500*time.Millisecond)
}

func (c *ConsulContainer) Terminate(ctx context.Context) error {
	if c.container != nil {
		return c.container.Terminate(ctx)
	}
	return nil
}
