package k8s

import (
	"context"
	"fmt"
	"strconv"
	"sync"
	"time"

	discoveryv1 "k8s.io/api/discovery/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/cache"
	"k8s.io/client-go/util/workqueue"

	"github.com/lightmesh/lightmesh/pkg/discovery"
)

type K8sWatcher struct {
	client     *kubernetes.Clientset
	namespace  string
	mu         sync.RWMutex
	watches    map[string]*k8sWatchContext
	stopCh     chan struct{}
	once       sync.Once
	controller cache.Controller
	store      cache.Store
	queue      workqueue.TypedRateLimitingInterface[types.NamespacedName]
}

type k8sWatchContext struct {
	serviceName string
	eventCh     chan *discovery.ServiceEvent
	ctx         context.Context
	cancel      context.CancelFunc
}

type endpointSliceKey struct {
	name      string
	namespace string
}

func NewK8sWatcher(client *kubernetes.Clientset, namespace string) *K8sWatcher {
	w := &K8sWatcher{
		client:    client,
		namespace: namespace,
		watches:   make(map[string]*k8sWatchContext),
		stopCh:    make(chan struct{}),
		queue: workqueue.NewTypedRateLimitingQueueWithConfig[types.NamespacedName](
			workqueue.DefaultTypedControllerRateLimiter[types.NamespacedName](),
			workqueue.TypedRateLimitingQueueConfig[types.NamespacedName]{
				Name: "endpointslice-watcher",
			},
		),
	}

	w.initController()
	return w
}

func (w *K8sWatcher) initController() {
	store, controller := cache.NewInformer(
		&cache.ListWatch{
			ListFunc: func(options metav1.ListOptions) (interface{}, error) {
				return w.client.DiscoveryV1().EndpointSlices(w.namespace).List(context.Background(), options)
			},
			WatchFunc: func(options metav1.ListOptions) (watch.Interface, error) {
				return w.client.DiscoveryV1().EndpointSlices(w.namespace).Watch(context.Background(), options)
			},
		},
		&discoveryv1.EndpointSlice{},
		0,
		cache.ResourceEventHandlerFuncs{
			AddFunc: func(obj interface{}) {
				es := obj.(*discoveryv1.EndpointSlice)
				w.enqueue(es)
				w.handleEvent(discovery.EventAdd, es)
			},
			UpdateFunc: func(oldObj, newObj interface{}) {
				oldES := oldObj.(*discoveryv1.EndpointSlice)
				newES := newObj.(*discoveryv1.EndpointSlice)
				if oldES.ResourceVersion == newES.ResourceVersion {
					return
				}
				w.enqueue(newES)
				w.handleUpdate(oldES, newES)
			},
			DeleteFunc: func(obj interface{}) {
				es, ok := obj.(*discoveryv1.EndpointSlice)
				if !ok {
					tombstone, ok := obj.(cache.DeletedFinalStateUnknown)
					if !ok {
						return
					}
					es, ok = tombstone.Obj.(*discoveryv1.EndpointSlice)
					if !ok {
						return
					}
				}
				w.handleEvent(discovery.EventDelete, es)
			},
		},
	)

	w.store = store
	w.controller = controller

	go w.controller.Run(w.stopCh)
	go w.processQueue()
}

func (w *K8sWatcher) enqueue(es *discoveryv1.EndpointSlice) {
	key := types.NamespacedName{
		Namespace: es.Namespace,
		Name:      es.Name,
	}
	w.queue.Add(key)
}

func (w *K8sWatcher) processQueue() {
	for w.processNextItem() {
	}
}

func (w *K8sWatcher) processNextItem() bool {
	key, shutdown := w.queue.Get()
	if shutdown {
		return false
	}
	defer w.queue.Done(key)

	w.queue.Forget(key)
	return true
}

func (w *K8sWatcher) Watch(ctx context.Context, serviceName string) (<-chan *discovery.ServiceEvent, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	if wc, ok := w.watches[serviceName]; ok {
		return wc.eventCh, nil
	}

	eventCh := make(chan *discovery.ServiceEvent, 100)
	ctx, cancel := context.WithCancel(ctx)

	wc := &k8sWatchContext{
		serviceName: serviceName,
		eventCh:     eventCh,
		ctx:         ctx,
		cancel:      cancel,
	}

	w.watches[serviceName] = wc

	w.sendExistingEvents(serviceName, eventCh)

	return eventCh, nil
}

func (w *K8sWatcher) Stop() {
	w.once.Do(func() {
		close(w.stopCh)
		w.queue.ShutDown()

		w.mu.Lock()
		defer w.mu.Unlock()

		for _, wc := range w.watches {
			wc.cancel()
			close(wc.eventCh)
		}
		w.watches = make(map[string]*k8sWatchContext)
	})
}

func (w *K8sWatcher) handleEvent(eventType discovery.EventType, es *discoveryv1.EndpointSlice) {
	serviceName := es.Labels[labelServiceName]
	if serviceName == "" {
		return
	}

	w.mu.RLock()
	wc, ok := w.watches[serviceName]
	w.mu.RUnlock()

	if !ok {
		return
	}

	instances := w.endpointSliceToInstances(es, serviceName)
	for _, instance := range instances {
		event := &discovery.ServiceEvent{
			Type:     eventType,
			Service:  serviceName,
			Instance: instance,
		}

		select {
		case wc.eventCh <- event:
		case <-wc.ctx.Done():
			return
		case <-w.stopCh:
			return
		}
	}
}

func (w *K8sWatcher) handleUpdate(oldES, newES *discoveryv1.EndpointSlice) {
	serviceName := newES.Labels[labelServiceName]
	if serviceName == "" {
		return
	}

	oldInstances := make(map[string]*discovery.ServiceInstance)
	for _, inst := range w.endpointSliceToInstances(oldES, serviceName) {
		oldInstances[inst.ID] = inst
	}

	newInstances := make(map[string]*discovery.ServiceInstance)
	for _, inst := range w.endpointSliceToInstances(newES, serviceName) {
		newInstances[inst.ID] = inst
	}

	w.mu.RLock()
	wc, ok := w.watches[serviceName]
	w.mu.RUnlock()

	if !ok {
		return
	}

	for id, inst := range newInstances {
		if _, exists := oldInstances[id]; !exists {
			w.sendEvent(wc, discovery.EventAdd, serviceName, inst)
		}
	}

	for id, oldInst := range oldInstances {
		newInst, exists := newInstances[id]
		if !exists {
			w.sendEvent(wc, discovery.EventDelete, serviceName, oldInst)
		} else if !w.isSameInstance(oldInst, newInst) {
			w.sendEvent(wc, discovery.EventUpdate, serviceName, newInst)
		}
	}
}

func (w *K8sWatcher) sendEvent(wc *k8sWatchContext, eventType discovery.EventType, serviceName string, instance *discovery.ServiceInstance) {
	event := &discovery.ServiceEvent{
		Type:     eventType,
		Service:  serviceName,
		Instance: instance,
	}

	select {
	case wc.eventCh <- event:
	case <-wc.ctx.Done():
	case <-w.stopCh:
	}
}

func (w *K8sWatcher) sendExistingEvents(serviceName string, eventCh chan *discovery.ServiceEvent) {
	for _, obj := range w.store.List() {
		es := obj.(*discoveryv1.EndpointSlice)
		if es.Labels[labelServiceName] == serviceName {
			instances := w.endpointSliceToInstances(es, serviceName)
			for _, instance := range instances {
				event := &discovery.ServiceEvent{
					Type:     discovery.EventAdd,
					Service:  serviceName,
					Instance: instance,
				}
				select {
				case eventCh <- event:
				default:
				}
			}
		}
	}
}

func (w *K8sWatcher) endpointSliceToInstances(es *discoveryv1.EndpointSlice, serviceName string) []*discovery.ServiceInstance {
	instances := make([]*discovery.ServiceInstance, 0)

	protocol := "http"
	version := "v1"
	weight := 100

	if es.Annotations != nil {
		if v, ok := es.Annotations[annotationProtocol]; ok {
			protocol = v
		}
		if v, ok := es.Annotations[annotationVersion]; ok {
			version = v
		}
		if v, ok := es.Annotations[annotationWeight]; ok {
			if w, err := strconv.Atoi(v); err == nil {
				weight = w
			}
		}
	}

	var port int32
	for _, p := range es.Ports {
		if p.Port != nil {
			port = *p.Port
			break
		}
	}

	for _, ep := range es.Endpoints {
		if ep.Conditions.Ready == nil || !*ep.Conditions.Ready {
			continue
		}

		for _, addr := range ep.Addresses {
			instance := &discovery.ServiceInstance{
				ID:        buildInstanceID(es.Name, ep),
				Name:      serviceName,
				Address:   addr,
				Port:      int(port),
				Protocol:  protocol,
				Version:   version,
				Metadata:  es.Annotations,
				Healthy:   true,
				Weight:    weight,
				Tags:      extractTagsFromLabels(es.Labels),
				CreatedAt: es.CreationTimestamp.Time,
				UpdatedAt: time.Now(),
			}
			instances = append(instances, instance)
		}
	}

	return instances
}

func (w *K8sWatcher) isSameInstance(a, b *discovery.ServiceInstance) bool {
	if a.Address != b.Address ||
		a.Port != b.Port ||
		a.Protocol != b.Protocol ||
		a.Version != b.Version ||
		a.Healthy != b.Healthy ||
		a.Weight != b.Weight ||
		len(a.Tags) != len(b.Tags) ||
		len(a.Metadata) != len(b.Metadata) {
		return false
	}

	for i, tag := range a.Tags {
		if tag != b.Tags[i] {
			return false
		}
	}

	for k, v := range a.Metadata {
		if b.Metadata[k] != v {
			return false
		}
	}

	return true
}

func (w *K8sWatcher) Unwatch(serviceName string) error {
	w.mu.Lock()
	defer w.mu.Unlock()

	wc, ok := w.watches[serviceName]
	if !ok {
		return fmt.Errorf("k8s: watch not found for service: %s", serviceName)
	}

	wc.cancel()
	close(wc.eventCh)
	delete(w.watches, serviceName)
	return nil
}
