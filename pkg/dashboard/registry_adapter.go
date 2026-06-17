package dashboard

import (
	"context"

	"github.com/lightmesh/lightmesh/pkg/dashboard/api"
	corediscovery "github.com/lightmesh/lightmesh/pkg/discovery"
)

type RegistryAdapter struct {
	registry corediscovery.Registry
}

func NewRegistryAdapter(registry corediscovery.Registry) *RegistryAdapter {
	return &RegistryAdapter{
		registry: registry,
	}
}

func (a *RegistryAdapter) DiscoverAll(ctx context.Context) (map[string][]*api.ServiceInstance, error) {
	services, err := a.registry.DiscoverAll(ctx)
	if err != nil {
		return nil, err
	}

	result := make(map[string][]*api.ServiceInstance)
	for name, instances := range services {
		apiInstances := make([]*api.ServiceInstance, len(instances))
		for i, inst := range instances {
			apiInstances[i] = convertInstance(inst)
		}
		result[name] = apiInstances
	}

	return result, nil
}

func (a *RegistryAdapter) Discover(ctx context.Context, serviceName string) ([]*api.ServiceInstance, error) {
	instances, err := a.registry.Discover(ctx, serviceName)
	if err != nil {
		return nil, err
	}

	apiInstances := make([]*api.ServiceInstance, len(instances))
	for i, inst := range instances {
		apiInstances[i] = convertInstance(inst)
	}

	return apiInstances, nil
}

func convertInstance(inst *corediscovery.ServiceInstance) *api.ServiceInstance {
	return &api.ServiceInstance{
		ID:        inst.ID,
		Name:      inst.Name,
		Address:   inst.Address,
		Port:      inst.Port,
		Protocol:  inst.Protocol,
		Version:   inst.Version,
		Metadata:  inst.Metadata,
		Healthy:   inst.Healthy,
		Weight:    inst.Weight,
		Tags:      inst.Tags,
		CreatedAt: inst.CreatedAt,
		UpdatedAt: inst.UpdatedAt,
	}
}
