package k8s

import (
	"context"
	"fmt"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	discoveryv1 "k8s.io/api/discovery/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
	"k8s.io/client-go/util/homedir"

	"github.com/lightmesh/lightmesh/pkg/discovery"
)

const (
	labelServiceName = "kubernetes.io/service-name"
	annotationProtocol = "discovery.lightmesh.io/protocol"
	annotationVersion  = "discovery.lightmesh.io/version"
	annotationWeight   = "discovery.lightmesh.io/weight"
)

type K8sRegistry struct {
	client    *kubernetes.Clientset
	config    *discovery.RegistryConfig
	namespace string
	mu        sync.RWMutex
	watcher   *K8sWatcher
}

func init() {
	discovery.Register("k8s", NewK8sRegistry)
}

func NewK8sRegistry(cfg *discovery.RegistryConfig) (discovery.Registry, error) {
	namespace := "default"
	if cfg.Options != nil {
		if v, ok := cfg.Options["namespace"].(string); ok {
			namespace = v
		}
	}

	config, err := buildKubeConfig(cfg)
	if err != nil {
		return nil, fmt.Errorf("k8s: build config failed: %w", err)
	}

	clientset, err := kubernetes.NewForConfig(config)
	if err != nil {
		return nil, fmt.Errorf("k8s: create client failed: %w", err)
	}

	r := &K8sRegistry{
		client:    clientset,
		config:    cfg,
		namespace: namespace,
	}

	return r, nil
}

func buildKubeConfig(cfg *discovery.RegistryConfig) (*rest.Config, error) {
	if cfg.Address != "" {
		config := &rest.Config{
			Host: cfg.Address,
		}
		if cfg.Options != nil {
			if v, ok := cfg.Options["token"].(string); ok {
				config.BearerToken = v
			}
			if v, ok := cfg.Options["insecure"].(bool); ok {
				config.Insecure = v
			}
		}
		return config, nil
	}

	config, err := rest.InClusterConfig()
	if err == nil {
		return config, nil
	}

	kubeconfig := filepath.Join(homedir.HomeDir(), ".kube", "config")
	if cfg.Options != nil {
		if v, ok := cfg.Options["kubeconfig"].(string); ok {
			kubeconfig = v
		}
	}

	return clientcmd.BuildConfigFromFlags("", kubeconfig)
}

func (r *K8sRegistry) Register(ctx context.Context, instance *discovery.ServiceInstance) error {
	return fmt.Errorf("k8s: register is not supported, use K8s service and endpointslice")
}

func (r *K8sRegistry) Deregister(ctx context.Context, instanceID string) error {
	return fmt.Errorf("k8s: deregister is not supported")
}

func (r *K8sRegistry) Discover(ctx context.Context, serviceName string) ([]*discovery.ServiceInstance, error) {
	labelSelector := fmt.Sprintf("%s=%s", labelServiceName, serviceName)
	opts := metav1.ListOptions{
		LabelSelector: labelSelector,
	}

	endpointSlices, err := r.client.DiscoveryV1().EndpointSlices(r.namespace).List(ctx, opts)
	if err != nil {
		return nil, fmt.Errorf("k8s: list endpointslices failed: %w", err)
	}

	if len(endpointSlices.Items) == 0 {
		return nil, &discovery.ErrServiceNotFound{Name: serviceName}
	}

	instances := make([]*discovery.ServiceInstance, 0)
	for _, es := range endpointSlices.Items {
		instances = append(instances, r.endpointSliceToInstances(&es, serviceName)...)
	}

	return instances, nil
}

func (r *K8sRegistry) DiscoverAll(ctx context.Context) (map[string][]*discovery.ServiceInstance, error) {
	opts := metav1.ListOptions{}

	endpointSlices, err := r.client.DiscoveryV1().EndpointSlices(r.namespace).List(ctx, opts)
	if err != nil {
		return nil, fmt.Errorf("k8s: list all endpointslices failed: %w", err)
	}

	result := make(map[string][]*discovery.ServiceInstance)
	for _, es := range endpointSlices.Items {
		serviceName := es.Labels[labelServiceName]
		if serviceName == "" {
			continue
		}
		result[serviceName] = append(result[serviceName], r.endpointSliceToInstances(&es, serviceName)...)
	}

	return result, nil
}

func (r *K8sRegistry) HealthCheck(ctx context.Context, instanceID string) (*discovery.ServiceHealth, error) {
	opts := metav1.ListOptions{}
	endpointSlices, err := r.client.DiscoveryV1().EndpointSlices(r.namespace).List(ctx, opts)
	if err != nil {
		return nil, fmt.Errorf("k8s: health check failed: %w", err)
	}

	for _, es := range endpointSlices.Items {
		for _, ep := range es.Endpoints {
			id := buildInstanceID(es.Name, ep)
			if id == instanceID {
				status := "passing"
				if ep.Conditions.Ready != nil && !*ep.Conditions.Ready {
					status = "critical"
				}
				return &discovery.ServiceHealth{
					InstanceID: instanceID,
					Status:     status,
					CheckID:    "k8s-ready",
					Output:     fmt.Sprintf("K8s endpoint ready: %v", ep.Conditions.Ready),
					UpdatedAt:  time.Now(),
				}, nil
			}
		}
	}

	return nil, &discovery.ErrInstanceNotFound{ID: instanceID}
}

func (r *K8sRegistry) Watcher() (discovery.Watcher, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.watcher == nil {
		r.watcher = NewK8sWatcher(r.client, r.namespace)
	}
	return r.watcher, nil
}

func (r *K8sRegistry) Close() error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.watcher != nil {
		r.watcher.Stop()
	}
	return nil
}

func (r *K8sRegistry) endpointSliceToInstances(es *discoveryv1.EndpointSlice, serviceName string) []*discovery.ServiceInstance {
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
				ID:       buildInstanceID(es.Name, ep),
				Name:     serviceName,
				Address:  addr,
				Port:     int(port),
				Protocol: protocol,
				Version:  version,
				Metadata: es.Annotations,
				Healthy:  true,
				Weight:   weight,
				Tags:     extractTagsFromLabels(es.Labels),
				CreatedAt: es.CreationTimestamp.Time,
				UpdatedAt: time.Now(),
			}
			instances = append(instances, instance)
		}
	}

	return instances
}

func buildInstanceID(sliceName string, ep discoveryv1.Endpoint) string {
	if len(ep.Addresses) > 0 {
		return fmt.Sprintf("%s-%s", sliceName, ep.Addresses[0])
	}
	return sliceName
}

func extractTagsFromLabels(labels map[string]string) []string {
	tags := make([]string, 0, len(labels))
	for k, v := range labels {
		if k != labelServiceName {
			tags = append(tags, fmt.Sprintf("%s=%s", k, v))
		}
	}
	return tags
}
