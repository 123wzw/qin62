package xds

import (
	"context"
	"fmt"
	"sync"

	"github.com/lightmesh/lightmesh/pkg/common/types"
	"github.com/lightmesh/lightmesh/pkg/xds/cache"

	clusterv3 "github.com/envoyproxy/go-control-plane/envoy/config/cluster/v3"
	"github.com/sirupsen/logrus"
)

type CDS struct {
	cache  *cache.SnapshotCache
	mu     sync.RWMutex
	logger *logrus.Entry
}

func NewCDS(cache *cache.SnapshotCache, logger *logrus.Logger) *CDS {
	return &CDS{
		cache:  cache,
		logger: logger.WithField("module", "cds"),
	}
}

func (c *CDS) GenerateClusters(node string, services []types.Service, policies map[string]*types.TrafficPolicy) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.logger.Infof("Generating clusters for node: %s, services: %d", node, len(services))

	var clusters []*clusterv3.Cluster
	for _, svc := range services {
		key := fmt.Sprintf("%s.%s", svc.Namespace, svc.Name)
		policy := policies[key]
		cluster := BuildCluster(svc, policy)
		clusters = append(clusters, cluster)
		c.logger.Debugf("Built cluster: %s with lb policy: %v", cluster.Name, cluster.LbPolicy)
	}

	if err := c.cache.SetClusters(node, clusters); err != nil {
		c.logger.Errorf("Failed to set clusters in cache: %v", err)
		return err
	}

	c.logger.Infof("Successfully generated %d clusters for node %s", len(clusters), node)
	return nil
}

func (c *CDS) GetClusters(ctx context.Context, node string) ([]*clusterv3.Cluster, error) {
	c.mu.RLock()
	defer c.mu.RUnlock()

	return c.cache.GetClusters(node)
}

func (c *CDS) RemoveClusters(node string) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.logger.Infof("Removing clusters for node: %s", node)
	return c.cache.RemoveClusters(node)
}

func (c *CDS) TypeURL() string {
	return "type.googleapis.com/envoy.config.cluster.v3.Cluster"
}
