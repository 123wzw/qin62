package consul

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/hashicorp/consul/api"
	"github.com/lightmesh/lightmesh/pkg/discovery"
)

type ConsulWatcher struct {
	client   *api.Client
	mu       sync.RWMutex
	watches  map[string]*watchContext
	stopCh   chan struct{}
	once     sync.Once
}

type watchContext struct {
	serviceName string
	eventCh     chan *discovery.ServiceEvent
	ctx         context.Context
	cancel      context.CancelFunc
	lastIndex   uint64
}

func NewConsulWatcher(client *api.Client) *ConsulWatcher {
	return &ConsulWatcher{
		client:  client,
		watches: make(map[string]*watchContext),
		stopCh:  make(chan struct{}),
	}
}

func (w *ConsulWatcher) Watch(ctx context.Context, serviceName string) (<-chan *discovery.ServiceEvent, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	if wc, ok := w.watches[serviceName]; ok {
		return wc.eventCh, nil
	}

	eventCh := make(chan *discovery.ServiceEvent, 100)
	ctx, cancel := context.WithCancel(ctx)

	wc := &watchContext{
		serviceName: serviceName,
		eventCh:     eventCh,
		ctx:         ctx,
		cancel:      cancel,
	}

	w.watches[serviceName] = wc

	go w.watchLoop(wc)

	return eventCh, nil
}

func (w *ConsulWatcher) Stop() {
	w.once.Do(func() {
		close(w.stopCh)

		w.mu.Lock()
		defer w.mu.Unlock()

		for _, wc := range w.watches {
			wc.cancel()
			close(wc.eventCh)
		}
		w.watches = make(map[string]*watchContext)
	})
}

func (w *ConsulWatcher) watchLoop(wc *watchContext) {
	previous := make(map[string]*api.ServiceEntry)

	for {
		select {
		case <-wc.ctx.Done():
			return
		case <-w.stopCh:
			return
		default:
		}

		opts := api.QueryOptions{
			WaitIndex: wc.lastIndex,
			WaitTime:  60 * time.Second,
			WithContext: wc.ctx,
		}

		entries, meta, err := w.client.Health().Service(wc.serviceName, "", true, &opts)
		if err != nil {
			select {
			case <-wc.ctx.Done():
				return
			case <-time.After(5 * time.Second):
			}
			continue
		}

		wc.lastIndex = meta.LastIndex

		current := make(map[string]*api.ServiceEntry)
		for _, entry := range entries {
			current[entry.Service.ID] = entry
		}

		for id, entry := range current {
			if prev, ok := previous[id]; !ok {
				wc.eventCh <- w.buildEvent(discovery.EventAdd, wc.serviceName, entry)
			} else if !w.isSameEntry(prev, entry) {
				wc.eventCh <- w.buildEvent(discovery.EventUpdate, wc.serviceName, entry)
			}
		}

		for id, entry := range previous {
			if _, ok := current[id]; !ok {
				wc.eventCh <- w.buildEvent(discovery.EventDelete, wc.serviceName, entry)
			}
		}

		previous = current
	}
}

func (w *ConsulWatcher) buildEvent(eventType discovery.EventType, serviceName string, entry *api.ServiceEntry) *discovery.ServiceEvent {
	instance := &discovery.ServiceInstance{
		ID:        entry.Service.ID,
		Name:      entry.Service.Service,
		Address:   entry.Service.Address,
		Port:      entry.Service.Port,
		Tags:      entry.Service.Tags,
		Metadata:  entry.Service.Meta,
		Weight:    entry.Service.Weights.Passing,
		Healthy:   true,
		CreatedAt: time.Now(),
		UpdatedAt: time.Now(),
	}

	for _, c := range entry.Checks {
		if c.ServiceID == entry.Service.ID && c.Status != api.HealthPassing {
			instance.Healthy = false
			break
		}
	}

	return &discovery.ServiceEvent{
		Type:     eventType,
		Service:  serviceName,
		Instance: instance,
	}
}

func (w *ConsulWatcher) isSameEntry(a, b *api.ServiceEntry) bool {
	if a.Service.Address != b.Service.Address ||
		a.Service.Port != b.Service.Port ||
		len(a.Service.Tags) != len(b.Service.Tags) ||
		len(a.Service.Meta) != len(b.Service.Meta) {
		return false
	}

	for i, tag := range a.Service.Tags {
		if tag != b.Service.Tags[i] {
			return false
		}
	}

	for k, v := range a.Service.Meta {
		if b.Service.Meta[k] != v {
			return false
		}
	}

	aHealthy := true
	bHealthy := true
	for _, c := range a.Checks {
		if c.ServiceID == a.Service.ID && c.Status != api.HealthPassing {
			aHealthy = false
			break
		}
	}
	for _, c := range b.Checks {
		if c.ServiceID == b.Service.ID && c.Status != api.HealthPassing {
			bHealthy = false
			break
		}
	}

	return aHealthy == bHealthy
}

func (w *ConsulWatcher) removeWatch(serviceName string) {
	w.mu.Lock()
	defer w.mu.Unlock()

	if wc, ok := w.watches[serviceName]; ok {
		wc.cancel()
		close(wc.eventCh)
		delete(w.watches, serviceName)
	}
}

func (w *ConsulWatcher) Unwatch(serviceName string) error {
	w.mu.RLock()
	_, ok := w.watches[serviceName]
	w.mu.RUnlock()

	if !ok {
		return fmt.Errorf("consul: watch not found for service: %s", serviceName)
	}

	w.removeWatch(serviceName)
	return nil
}
