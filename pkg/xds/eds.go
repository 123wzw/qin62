package xds

import (
	"context"
	"fmt"
	"sync"

	"github.com/lightmesh/lightmesh/pkg/common/types"
	"github.com/lightmesh/lightmesh/pkg/xds/cache"

	endpointv3 "github.com/envoyproxy/go-control-plane/envoy/config/endpoint/v3"
	"github.com/sirupsen/logrus"
)

type EDS struct {
	cache  *cache.SnapshotCache
	mu     sync.RWMutex
	logger *logrus.Entry
}

func NewEDS(cache *cache.SnapshotCache, logger *logrus.Logger) *EDS {
	return &EDS{
		cache:  cache,
		logger: logger.WithField("module", "eds"),
	}
}

func (e *EDS) GenerateEndpoints(node string, serviceEndpoints map[string][]types.Endpoint) error {
	e.mu.Lock()
	defer e.mu.Unlock()

	e.logger.Infof("Generating endpoints for node: %s, services: %d", node, len(serviceEndpoints))

	var endpoints []*endpointv3.ClusterLoadAssignment
	for clusterName, eps := range serviceEndpoints {
		cla := BuildEndpoint(clusterName, eps)
		endpoints = append(endpoints, cla)
		e.logger.Debugf("Built endpoint for cluster %s with %d endpoints", clusterName, len(eps))
	}

	if err := e.cache.SetEndpoints(node, endpoints); err != nil {
		e.logger.Errorf("Failed to set endpoints in cache: %v", err)
		return err
	}

	e.logger.Infof("Successfully generated %d endpoint assignments for node %s", len(endpoints), node)
	return nil
}

func (e *EDS) UpdateEndpoint(node, clusterName string, endpoints []types.Endpoint) error {
	e.mu.Lock()
	defer e.mu.Unlock()

	e.logger.Infof("Updating endpoints for node: %s, cluster: %s, endpoints: %d", node, clusterName, len(endpoints))

	cla := BuildEndpoint(clusterName, endpoints)
	if err := e.cache.UpdateEndpoint(node, cla); err != nil {
		e.logger.Errorf("Failed to update endpoint in cache: %v", err)
		return err
	}

	e.logger.Infof("Successfully updated endpoints for cluster %s on node %s", clusterName, node)
	return nil
}

func (e *EDS) GetEndpoints(ctx context.Context, node string) ([]*endpointv3.ClusterLoadAssignment, error) {
	e.mu.RLock()
	defer e.mu.RUnlock()

	return e.cache.GetEndpoints(node)
}

func (e *EDS) RemoveEndpoints(node string) error {
	e.mu.Lock()
	defer e.mu.Unlock()

	e.logger.Infof("Removing endpoints for node: %s", node)
	return e.cache.RemoveEndpoints(node)
}

func (e *EDS) TypeURL() string {
	return "type.googleapis.com/envoy.config.endpoint.v3.ClusterLoadAssignment"
}

func BuildClusterName(namespace, serviceName string) string {
	return fmt.Sprintf("%s.%s", namespace, serviceName)
}
