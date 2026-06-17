package cache

import (
	"sync"

	"github.com/sirupsen/logrus"
)

type Cache struct {
	snapshotCache *SnapshotCache
	logger        *logrus.Entry
	mu            sync.RWMutex
}

func NewCache(logger *logrus.Logger) *Cache {
	return &Cache{
		snapshotCache: NewSnapshotCache(),
		logger:        logger.WithField("module", "xds-cache"),
	}
}

func (c *Cache) GetSnapshotCache() *SnapshotCache {
	return c.snapshotCache
}

func (c *Cache) GetSnapshot(node string) (*Snapshot, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()

	return c.snapshotCache.GetSnapshot(node)
}

func (c *Cache) CreateSnapshot(node string) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.logger.Infof("Creating snapshot for node: %s", node)
	return c.snapshotCache.CreateSnapshot(node)
}

func (c *Cache) RemoveSnapshot(node string) {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.logger.Infof("Removing snapshot for node: %s", node)
	c.snapshotCache.RemoveSnapshot(node)
}

func (c *Cache) CreateWatcher(node string) (<-chan *WatchEvent, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.logger.Infof("Creating watcher for node: %s", node)
	return c.snapshotCache.CreateWatcher(node)
}

func (c *Cache) RemoveWatcher(node string) {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.logger.Infof("Removing watcher for node: %s", node)
	c.snapshotCache.RemoveWatcher(node)
}

func (c *Cache) SubscribeResources(node, typeURL string, resources []string) error {
	c.mu.RLock()
	defer c.mu.RUnlock()

	return c.snapshotCache.SubscribeResources(node, typeURL, resources)
}

func (c *Cache) GetVersion(node string) (uint64, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()

	snapshot, ok := c.snapshotCache.GetSnapshot(node)
	if !ok {
		return 0, false
	}
	return snapshot.Version(), true
}

func (c *Cache) HasNode(node string) bool {
	c.mu.RLock()
	defer c.mu.RUnlock()

	_, ok := c.snapshotCache.GetSnapshot(node)
	return ok
}

func (c *Cache) ListNodes() []string {
	c.mu.RLock()
	defer c.mu.RUnlock()

	c.snapshotCache.mu.RLock()
	defer c.snapshotCache.mu.RUnlock()

	nodes := make([]string, 0, len(c.snapshotCache.snapshots))
	for node := range c.snapshotCache.snapshots {
		nodes = append(nodes, node)
	}
	return nodes
}

func (c *Cache) SetListeners(node string, listeners interface{}) error {
	return c.snapshotCache.SetListeners(node, nil)
}

func (c *Cache) GetListeners(node string) (interface{}, error) {
	return c.snapshotCache.GetListeners(node)
}

func (c *Cache) RemoveListeners(node string) error {
	return c.snapshotCache.RemoveListeners(node)
}

func (c *Cache) SetRoutes(node string, routes interface{}) error {
	return c.snapshotCache.SetRoutes(node, nil)
}

func (c *Cache) GetRoutes(node string) (interface{}, error) {
	return c.snapshotCache.GetRoutes(node)
}

func (c *Cache) RemoveRoutes(node string) error {
	return c.snapshotCache.RemoveRoutes(node)
}

func (c *Cache) SetClusters(node string, clusters interface{}) error {
	return c.snapshotCache.SetClusters(node, nil)
}

func (c *Cache) GetClusters(node string) (interface{}, error) {
	return c.snapshotCache.GetClusters(node)
}

func (c *Cache) RemoveClusters(node string) error {
	return c.snapshotCache.RemoveClusters(node)
}

func (c *Cache) SetEndpoints(node string, endpoints interface{}) error {
	return c.snapshotCache.SetEndpoints(node, nil)
}

func (c *Cache) UpdateEndpoint(node string, endpoint interface{}) error {
	return nil
}

func (c *Cache) GetEndpoints(node string) (interface{}, error) {
	return c.snapshotCache.GetEndpoints(node)
}

func (c *Cache) RemoveEndpoints(node string) error {
	return c.snapshotCache.RemoveEndpoints(node)
}
