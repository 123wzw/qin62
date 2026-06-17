package xds

import (
	"context"
	"sync"

	"github.com/lightmesh/lightmesh/pkg/common/types"
	"github.com/lightmesh/lightmesh/pkg/xds/cache"

	routev3 "github.com/envoyproxy/go-control-plane/envoy/config/route/v3"
	"github.com/sirupsen/logrus"
)

type RDS struct {
	cache  *cache.SnapshotCache
	mu     sync.RWMutex
	logger *logrus.Entry
}

func NewRDS(cache *cache.SnapshotCache, logger *logrus.Logger) *RDS {
	return &RDS{
		cache:  cache,
		logger: logger.WithField("module", "rds"),
	}
}

func (r *RDS) GenerateRoutes(node string, trafficRoutes []types.TrafficRoute) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.logger.Infof("Generating routes for node: %s, routes: %d", node, len(trafficRoutes))

	var routeConfigs []*routev3.RouteConfiguration
	for _, tr := range trafficRoutes {
		rc, err := BuildRouteConfiguration(tr)
		if err != nil {
			r.logger.Errorf("Failed to build route configuration for %s.%s: %v", tr.Namespace, tr.Name, err)
			return err
		}
		routeConfigs = append(routeConfigs, rc)
		r.logger.Debugf("Built route configuration: %s with %d virtual hosts", rc.Name, len(rc.VirtualHosts))
	}

	if err := r.cache.SetRoutes(node, routeConfigs); err != nil {
		r.logger.Errorf("Failed to set routes in cache: %v", err)
		return err
	}

	r.logger.Infof("Successfully generated %d route configurations for node %s", len(routeConfigs), node)
	return nil
}

func (r *RDS) GetRoutes(ctx context.Context, node string) ([]*routev3.RouteConfiguration, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	return r.cache.GetRoutes(node)
}

func (r *RDS) RemoveRoutes(node string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.logger.Infof("Removing routes for node: %s", node)
	return r.cache.RemoveRoutes(node)
}

func (r *RDS) TypeURL() string {
	return "type.googleapis.com/envoy.config.route.v3.RouteConfiguration"
}
