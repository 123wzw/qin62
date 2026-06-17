package cache

import (
	"fmt"
	"sync"
	"sync/atomic"

	corev3 "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	endpointv3 "github.com/envoyproxy/go-control-plane/envoy/config/endpoint/v3"
	clusterv3 "github.com/envoyproxy/go-control-plane/envoy/config/cluster/v3"
	routev3 "github.com/envoyproxy/go-control-plane/envoy/config/route/v3"
	listenerv3 "github.com/envoyproxy/go-control-plane/envoy/config/listener/v3"
	"google.golang.org/protobuf/proto"
)

type ResourceType string

const (
	TypeListener  ResourceType = "type.googleapis.com/envoy.config.listener.v3.Listener"
	TypeRoute     ResourceType = "type.googleapis.com/envoy.config.route.v3.RouteConfiguration"
	TypeCluster   ResourceType = "type.googleapis.com/envoy.config.cluster.v3.Cluster"
	TypeEndpoint  ResourceType = "type.googleapis.com/envoy.config.endpoint.v3.ClusterLoadAssignment"
)

type Snapshot struct {
	version    uint64
	listeners  map[string]*listenerv3.Listener
	routes     map[string]*routev3.RouteConfiguration
	clusters   map[string]*clusterv3.Cluster
	endpoints  map[string]*endpointv3.ClusterLoadAssignment
	mu         sync.RWMutex
}

func NewSnapshot(version uint64) *Snapshot {
	return &Snapshot{
		version:    version,
		listeners:  make(map[string]*listenerv3.Listener),
		routes:     make(map[string]*routev3.RouteConfiguration),
		clusters:   make(map[string]*clusterv3.Cluster),
		endpoints:  make(map[string]*endpointv3.ClusterLoadAssignment),
	}
}

func (s *Snapshot) Version() uint64 {
	return s.version
}

func (s *Snapshot) SetListeners(listeners []*listenerv3.Listener) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.listeners = make(map[string]*listenerv3.Listener)
	for _, l := range listeners {
		s.listeners[l.Name] = l
	}
}

func (s *Snapshot) GetListeners() []*listenerv3.Listener {
	s.mu.RLock()
	defer s.mu.RUnlock()

	result := make([]*listenerv3.Listener, 0, len(s.listeners))
	for _, l := range s.listeners {
		result = append(result, l)
	}
	return result
}

func (s *Snapshot) GetListener(name string) (*listenerv3.Listener, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	l, ok := s.listeners[name]
	return l, ok
}

func (s *Snapshot) SetRoutes(routes []*routev3.RouteConfiguration) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.routes = make(map[string]*routev3.RouteConfiguration)
	for _, r := range routes {
		s.routes[r.Name] = r
	}
}

func (s *Snapshot) GetRoutes() []*routev3.RouteConfiguration {
	s.mu.RLock()
	defer s.mu.RUnlock()

	result := make([]*routev3.RouteConfiguration, 0, len(s.routes))
	for _, r := range s.routes {
		result = append(result, r)
	}
	return result
}

func (s *Snapshot) GetRoute(name string) (*routev3.RouteConfiguration, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	r, ok := s.routes[name]
	return r, ok
}

func (s *Snapshot) SetClusters(clusters []*clusterv3.Cluster) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.clusters = make(map[string]*clusterv3.Cluster)
	for _, c := range clusters {
		s.clusters[c.Name] = c
	}
}

func (s *Snapshot) GetClusters() []*clusterv3.Cluster {
	s.mu.RLock()
	defer s.mu.RUnlock()

	result := make([]*clusterv3.Cluster, 0, len(s.clusters))
	for _, c := range s.clusters {
		result = append(result, c)
	}
	return result
}

func (s *Snapshot) GetCluster(name string) (*clusterv3.Cluster, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	c, ok := s.clusters[name]
	return c, ok
}

func (s *Snapshot) SetEndpoints(endpoints []*endpointv3.ClusterLoadAssignment) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.endpoints = make(map[string]*endpointv3.ClusterLoadAssignment)
	for _, e := range endpoints {
		s.endpoints[e.ClusterName] = e
	}
}

func (s *Snapshot) UpdateEndpoint(endpoint *endpointv3.ClusterLoadAssignment) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.endpoints[endpoint.ClusterName] = endpoint
}

func (s *Snapshot) GetEndpoints() []*endpointv3.ClusterLoadAssignment {
	s.mu.RLock()
	defer s.mu.RUnlock()

	result := make([]*endpointv3.ClusterLoadAssignment, 0, len(s.endpoints))
	for _, e := range s.endpoints {
		result = append(result, e)
	}
	return result
}

func (s *Snapshot) GetEndpoint(name string) (*endpointv3.ClusterLoadAssignment, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	e, ok := s.endpoints[name]
	return e, ok
}

func (s *Snapshot) GetResources(typeURL string) map[string]proto.Message {
	s.mu.RLock()
	defer s.mu.RUnlock()

	result := make(map[string]proto.Message)

	switch ResourceType(typeURL) {
	case TypeListener:
		for k, v := range s.listeners {
			result[k] = v
		}
	case TypeRoute:
		for k, v := range s.routes {
			result[k] = v
		}
	case TypeCluster:
		for k, v := range s.clusters {
			result[k] = v
		}
	case TypeEndpoint:
		for k, v := range s.endpoints {
			result[k] = v
		}
	}

	return result
}

func (s *Snapshot) Diff(prev *Snapshot, typeURL string) (added []proto.Message, removed []string, changed bool) {
	if prev == nil {
		resources := s.GetResources(typeURL)
		for _, v := range resources {
			added = append(added, v)
		}
		return added, nil, len(added) > 0
	}

	prevResources := prev.GetResources(typeURL)
	currResources := s.GetResources(typeURL)

	for name, curr := range currResources {
		if prev, ok := prevResources[name]; !ok {
			added = append(added, curr)
			changed = true
		} else if !proto.Equal(prev, curr) {
			added = append(added, curr)
			changed = true
		}
	}

	for name := range prevResources {
		if _, ok := currResources[name]; !ok {
			removed = append(removed, name)
			changed = true
		}
	}

	return added, removed, changed
}

func (s *Snapshot) Clone() *Snapshot {
	s.mu.RLock()
	defer s.mu.RUnlock()

	clone := NewSnapshot(s.version)

	for k, v := range s.listeners {
		clone.listeners[k] = proto.Clone(v).(*listenerv3.Listener)
	}
	for k, v := range s.routes {
		clone.routes[k] = proto.Clone(v).(*routev3.RouteConfiguration)
	}
	for k, v := range s.clusters {
		clone.clusters[k] = proto.Clone(v).(*clusterv3.Cluster)
	}
	for k, v := range s.endpoints {
		clone.endpoints[k] = proto.Clone(v).(*endpointv3.ClusterLoadAssignment)
	}

	return clone
}

type WatchEvent struct {
	TypeURL  string
	Version  uint64
	Added    []proto.Message
	Removed  []string
	NodeID   string
}

type SnapshotCache struct {
	snapshots    map[string]*Snapshot
	pending      map[string]*Snapshot
	version      uint64
	mu           sync.RWMutex
	watchers     map[string]*Watcher
	subscriptions map[string]map[string][]string
	logger       interface{}
}

func NewSnapshotCache() *SnapshotCache {
	return &SnapshotCache{
		snapshots:     make(map[string]*Snapshot),
		pending:       make(map[string]*Snapshot),
		watchers:      make(map[string]*Watcher),
		subscriptions: make(map[string]map[string][]string),
	}
}

func (c *SnapshotCache) nextVersion() uint64 {
	return atomic.AddUint64(&c.version, 1)
}

func (c *SnapshotCache) GetSnapshot(node string) (*Snapshot, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()

	s, ok := c.snapshots[node]
	return s, ok
}

func (c *SnapshotCache) SetListeners(node string, listeners []*listenerv3.Listener) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	pending, ok := c.pending[node]
	if !ok {
		pending = NewSnapshot(0)
		c.pending[node] = pending
	}

	pending.SetListeners(listeners)
	return nil
}

func (c *SnapshotCache) GetListeners(node string) ([]*listenerv3.Listener, error) {
	c.mu.RLock()
	defer c.mu.RUnlock()

	s, ok := c.snapshots[node]
	if !ok {
		return nil, fmt.Errorf("snapshot not found for node: %s", node)
	}
	return s.GetListeners(), nil
}

func (c *SnapshotCache) RemoveListeners(node string) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if pending, ok := c.pending[node]; ok {
		pending.SetListeners(nil)
	}
	return nil
}

func (c *SnapshotCache) SetRoutes(node string, routes []*routev3.RouteConfiguration) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	pending, ok := c.pending[node]
	if !ok {
		pending = NewSnapshot(0)
		c.pending[node] = pending
	}

	pending.SetRoutes(routes)
	return nil
}

func (c *SnapshotCache) GetRoutes(node string) ([]*routev3.RouteConfiguration, error) {
	c.mu.RLock()
	defer c.mu.RUnlock()

	s, ok := c.snapshots[node]
	if !ok {
		return nil, fmt.Errorf("snapshot not found for node: %s", node)
	}
	return s.GetRoutes(), nil
}

func (c *SnapshotCache) RemoveRoutes(node string) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if pending, ok := c.pending[node]; ok {
		pending.SetRoutes(nil)
	}
	return nil
}

func (c *SnapshotCache) SetClusters(node string, clusters []*clusterv3.Cluster) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	pending, ok := c.pending[node]
	if !ok {
		pending = NewSnapshot(0)
		c.pending[node] = pending
	}

	pending.SetClusters(clusters)
	return nil
}

func (c *SnapshotCache) GetClusters(node string) ([]*clusterv3.Cluster, error) {
	c.mu.RLock()
	defer c.mu.RUnlock()

	s, ok := c.snapshots[node]
	if !ok {
		return nil, fmt.Errorf("snapshot not found for node: %s", node)
	}
	return s.GetClusters(), nil
}

func (c *SnapshotCache) RemoveClusters(node string) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if pending, ok := c.pending[node]; ok {
		pending.SetClusters(nil)
	}
	return nil
}

func (c *SnapshotCache) SetEndpoints(node string, endpoints []*endpointv3.ClusterLoadAssignment) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	pending, ok := c.pending[node]
	if !ok {
		pending = NewSnapshot(0)
		c.pending[node] = pending
	}

	pending.SetEndpoints(endpoints)
	return nil
}

func (c *SnapshotCache) UpdateEndpoint(node string, endpoint *endpointv3.ClusterLoadAssignment) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	pending, ok := c.pending[node]
	if !ok {
		pending = NewSnapshot(0)
		c.pending[node] = pending
	}

	pending.UpdateEndpoint(endpoint)

	if snapshot, ok := c.snapshots[node]; ok {
		snapshot.UpdateEndpoint(endpoint)
		c.notifyWatchers(node, string(TypeEndpoint), snapshot)
	}

	return nil
}

func (c *SnapshotCache) GetEndpoints(node string) ([]*endpointv3.ClusterLoadAssignment, error) {
	c.mu.RLock()
	defer c.mu.RUnlock()

	s, ok := c.snapshots[node]
	if !ok {
		return nil, fmt.Errorf("snapshot not found for node: %s", node)
	}
	return s.GetEndpoints(), nil
}

func (c *SnapshotCache) RemoveEndpoints(node string) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if pending, ok := c.pending[node]; ok {
		pending.SetEndpoints(nil)
	}
	return nil
}

func (c *SnapshotCache) CreateSnapshot(node string) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	pending, ok := c.pending[node]
	if !ok {
		return fmt.Errorf("no pending snapshot for node: %s", node)
	}

	version := c.nextVersion()
	newSnapshot := pending.Clone()
	newSnapshot.version = version

	prev := c.snapshots[node]
	c.snapshots[node] = newSnapshot

	delete(c.pending, node)

	c.notifyAllWatchers(node, prev, newSnapshot)

	return nil
}

func (c *SnapshotCache) RemoveSnapshot(node string) {
	c.mu.Lock()
	defer c.mu.Unlock()

	delete(c.snapshots, node)
	delete(c.pending, node)
}

func (c *SnapshotCache) SubscribeResources(node, typeURL string, resources []string) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if _, ok := c.subscriptions[node]; !ok {
		c.subscriptions[node] = make(map[string][]string)
	}

	c.subscriptions[node][typeURL] = resources

	if snapshot, ok := c.snapshots[node]; ok {
		if watcher, ok := c.watchers[node]; ok {
			added, _, _ := snapshot.Diff(nil, typeURL)
			filtered := c.filterBySubscription(node, typeURL, added)
			if len(filtered) > 0 {
				event := &WatchEvent{
					TypeURL: typeURL,
					Version: snapshot.Version(),
					Added:   filtered,
					NodeID:  node,
				}
				watcher.Send(event)
			}
		}
	}

	return nil
}

func (c *SnapshotCache) filterBySubscription(node, typeURL string, resources []proto.Message) []proto.Message {
	subs, ok := c.subscriptions[node]
	if !ok {
		return resources
	}

	resourceNames, ok := subs[typeURL]
	if !ok || len(resourceNames) == 0 {
		return resources
	}

	nameSet := make(map[string]bool)
	for _, name := range resourceNames {
		nameSet[name] = true
	}

	var filtered []proto.Message
	for _, res := range resources {
		if name, err := getResourceName(res); err == nil {
			if nameSet[name] {
				filtered = append(filtered, res)
			}
		}
	}

	return filtered
}

func (c *SnapshotCache) notifyAllWatchers(node string, prev, curr *Snapshot) {
	types := []string{string(TypeListener), string(TypeRoute), string(TypeCluster), string(TypeEndpoint)}

	for _, typeURL := range types {
		added, removed, changed := curr.Diff(prev, typeURL)
		if !changed {
			continue
		}

		c.notifyWatchers(node, typeURL, curr)
	}
}

func (c *SnapshotCache) notifyWatchers(node, typeURL string, snapshot *Snapshot) {
	watcher, ok := c.watchers[node]
	if !ok {
		return
	}

	var prev *Snapshot
	if s, ok := c.snapshots[node]; ok {
		prev = s
	}

	added, removed, changed := snapshot.Diff(prev, typeURL)
	if !changed {
		return
	}

	filteredAdded := c.filterBySubscription(node, typeURL, added)
	filteredRemoved := c.filterRemovedBySubscription(node, typeURL, removed)

	if len(filteredAdded) == 0 && len(filteredRemoved) == 0 {
		return
	}

	event := &WatchEvent{
		TypeURL: typeURL,
		Version: snapshot.Version(),
		Added:   filteredAdded,
		Removed: filteredRemoved,
		NodeID:  node,
	}

	watcher.Send(event)
}

func (c *SnapshotCache) filterRemovedBySubscription(node, typeURL string, removed []string) []string {
	subs, ok := c.subscriptions[node]
	if !ok {
		return removed
	}

	resourceNames, ok := subs[typeURL]
	if !ok || len(resourceNames) == 0 {
		return removed
	}

	nameSet := make(map[string]bool)
	for _, name := range resourceNames {
		nameSet[name] = true
	}

	var filtered []string
	for _, name := range removed {
		if nameSet[name] {
			filtered = append(filtered, name)
		}
	}

	return filtered
}

func (c *SnapshotCache) CreateWatcher(node string) (<-chan *WatchEvent, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if _, ok := c.watchers[node]; ok {
		return nil, fmt.Errorf("watcher already exists for node: %s", node)
	}

	watcher := NewWatcher(node)
	c.watchers[node] = watcher

	return watcher.Events(), nil
}

func (c *SnapshotCache) RemoveWatcher(node string) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if watcher, ok := c.watchers[node]; ok {
		watcher.Stop()
		delete(c.watchers, node)
	}

	delete(c.subscriptions, node)
}

func getResourceName(res proto.Message) (string, error) {
	switch r := res.(type) {
	case *listenerv3.Listener:
		return r.GetName(), nil
	case *routev3.RouteConfiguration:
		return r.GetName(), nil
	case *clusterv3.Cluster:
		return r.GetName(), nil
	case *endpointv3.ClusterLoadAssignment:
		return r.GetClusterName(), nil
	case interface{ GetName() string }:
		return r.GetName(), nil
	default:
		return "", fmt.Errorf("resource does not implement GetName(): %T", res)
	}
}
