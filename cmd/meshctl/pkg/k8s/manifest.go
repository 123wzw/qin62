package k8s

import (
	"fmt"
	"strings"

	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	appsv1 "k8s.io/api/apps/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	sigyaml "sigs.k8s.io/yaml"
)

type InstallOptions struct {
	Namespace          string
	ControlPlaneRepo   string
	ControlPlaneTag    string
	DataplaneImage     string
	EtcdEndpoints      string
	ConsulAddress      string
	JaegerAddress      string
	Mode               string
}

func GenerateNamespace(opts *InstallOptions) *corev1.Namespace {
	return &corev1.Namespace{
		TypeMeta: metav1.TypeMeta{
			APIVersion: "v1",
			Kind:       "Namespace",
		},
		ObjectMeta: metav1.ObjectMeta{
			Name: opts.Namespace,
			Labels: map[string]string{
				"app.kubernetes.io/name":       "lightmesh",
				"app.kubernetes.io/component":  "system",
			},
		},
	}
}

func GenerateServiceAccount(opts *InstallOptions) *corev1.ServiceAccount {
	return &corev1.ServiceAccount{
		TypeMeta: metav1.TypeMeta{
			APIVersion: "v1",
			Kind:       "ServiceAccount",
		},
		ObjectMeta: metav1.ObjectMeta{
			Name:      "lightmesh-control-plane",
			Namespace: opts.Namespace,
			Labels: map[string]string{
				"app.kubernetes.io/name":       "lightmesh",
				"app.kubernetes.io/component":  "control-plane",
			},
		},
	}
}

func GenerateClusterRole(opts *InstallOptions) *rbacv1.ClusterRole {
	return &rbacv1.ClusterRole{
		TypeMeta: metav1.TypeMeta{
			APIVersion: "rbac.authorization.k8s.io/v1",
			Kind:       "ClusterRole",
		},
		ObjectMeta: metav1.ObjectMeta{
			Name: "lightmesh-control-plane",
			Labels: map[string]string{
				"app.kubernetes.io/name":       "lightmesh",
				"app.kubernetes.io/component":  "control-plane",
			},
		},
		Rules: []rbacv1.PolicyRule{
			{
				APIGroups: []string{""},
				Resources: []string{"pods", "services", "endpoints", "namespaces", "nodes"},
				Verbs:     []string{"get", "list", "watch"},
			},
			{
				APIGroups: []string{"apps"},
				Resources: []string{"deployments", "replicasets", "daemonsets"},
				Verbs:     []string{"get", "list", "watch"},
			},
			{
				APIGroups: []string{""},
				Resources: []string{"secrets", "configmaps"},
				Verbs:     []string{"get", "list", "watch", "create", "update", "patch"},
			},
		},
	}
}

func GenerateClusterRoleBinding(opts *InstallOptions) *rbacv1.ClusterRoleBinding {
	return &rbacv1.ClusterRoleBinding{
		TypeMeta: metav1.TypeMeta{
			APIVersion: "rbac.authorization.k8s.io/v1",
			Kind:       "ClusterRoleBinding",
		},
		ObjectMeta: metav1.ObjectMeta{
			Name: "lightmesh-control-plane",
			Labels: map[string]string{
				"app.kubernetes.io/name":       "lightmesh",
				"app.kubernetes.io/component":  "control-plane",
			},
		},
		Subjects: []rbacv1.Subject{
			{
				Kind:      "ServiceAccount",
				Name:      "lightmesh-control-plane",
				Namespace: opts.Namespace,
			},
		},
		RoleRef: rbacv1.RoleRef{
			APIGroup: "rbac.authorization.k8s.io",
			Kind:     "ClusterRole",
			Name:     "lightmesh-control-plane",
		},
	}
}

func GenerateConfigMap(opts *InstallOptions) *corev1.ConfigMap {
	return &corev1.ConfigMap{
		TypeMeta: metav1.TypeMeta{
			APIVersion: "v1",
			Kind:       "ConfigMap",
		},
		ObjectMeta: metav1.ObjectMeta{
			Name:      "lightmesh-config",
			Namespace: opts.Namespace,
			Labels: map[string]string{
				"app.kubernetes.io/name":       "lightmesh",
				"app.kubernetes.io/component":  "control-plane",
			},
		},
		Data: map[string]string{
			"config.yaml": fmt.Sprintf(`
server:
  httpPort: 8080
  grpcPort: 15010
  xdsPort: 15012

dataplane:
  image: %s

registry:
  type: consul
  consul:
    address: %s

storage:
  type: etcd
  etcd:
    endpoints: [%s]

telemetry:
  tracing:
    type: jaeger
    jaeger:
      endpoint: %s
`, opts.DataplaneImage, opts.ConsulAddress, opts.EtcdEndpoints, opts.JaegerAddress),
		},
	}
}

func GenerateDeployment(opts *InstallOptions) *appsv1.Deployment {
	replicas := int32(3)
	image := fmt.Sprintf("%s:%s", opts.ControlPlaneRepo, opts.ControlPlaneTag)

	return &appsv1.Deployment{
		TypeMeta: metav1.TypeMeta{
			APIVersion: "apps/v1",
			Kind:       "Deployment",
		},
		ObjectMeta: metav1.ObjectMeta{
			Name:      "lightmesh-control-plane",
			Namespace: opts.Namespace,
			Labels: map[string]string{
				"app.kubernetes.io/name":       "lightmesh",
				"app.kubernetes.io/component":  "control-plane",
				"app.kubernetes.io/version":    opts.ControlPlaneTag,
			},
		},
		Spec: appsv1.DeploymentSpec{
			Replicas: &replicas,
			Selector: &metav1.LabelSelector{
				MatchLabels: map[string]string{
					"app.kubernetes.io/name":      "lightmesh",
					"app.kubernetes.io/component": "control-plane",
				},
			},
			Strategy: appsv1.DeploymentStrategy{
				Type: appsv1.RollingUpdateDeploymentStrategyType,
				RollingUpdate: &appsv1.RollingUpdateDeployment{
					MaxSurge:       &intstr.IntOrString{Type: intstr.Int, IntVal: 1},
					MaxUnavailable: &intstr.IntOrString{Type: intstr.Int, IntVal: 1},
				},
			},
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{
					Labels: map[string]string{
						"app.kubernetes.io/name":      "lightmesh",
						"app.kubernetes.io/component": "control-plane",
					},
					Annotations: map[string]string{
						"prometheus.io/scrape": "true",
						"prometheus.io/port":   "9090",
					},
				},
				Spec: corev1.PodSpec{
					ServiceAccountName: "lightmesh-control-plane",
					Containers: []corev1.Container{
						{
							Name:            "control-plane",
							Image:           image,
							ImagePullPolicy: corev1.PullIfNotPresent,
							Ports: []corev1.ContainerPort{
								{
									Name:          "http",
									ContainerPort: 8080,
									Protocol:      corev1.ProtocolTCP,
								},
								{
									Name:          "grpc",
									ContainerPort: 15010,
									Protocol:      corev1.ProtocolTCP,
								},
								{
									Name:          "xds",
									ContainerPort: 15012,
									Protocol:      corev1.ProtocolTCP,
								},
								{
									Name:          "metrics",
									ContainerPort: 9090,
									Protocol:      corev1.ProtocolTCP,
								},
							},
							Resources: corev1.ResourceRequirements{
								Requests: corev1.ResourceList{
									corev1.ResourceCPU:    resource.MustParse("250m"),
									corev1.ResourceMemory: resource.MustParse("512Mi"),
								},
								Limits: corev1.ResourceList{
									corev1.ResourceCPU:    resource.MustParse("1000m"),
									corev1.ResourceMemory: resource.MustParse("1Gi"),
								},
							},
							LivenessProbe: &corev1.Probe{
								ProbeHandler: corev1.ProbeHandler{
									HTTPGet: &corev1.HTTPGetAction{
										Path: "/healthz",
										Port: intstr.FromInt(8080),
									},
								},
								InitialDelaySeconds: 30,
								PeriodSeconds:       10,
								TimeoutSeconds:      5,
								SuccessThreshold:    1,
								FailureThreshold:    3,
							},
							ReadinessProbe: &corev1.Probe{
								ProbeHandler: corev1.ProbeHandler{
									HTTPGet: &corev1.HTTPGetAction{
										Path: "/ready",
										Port: intstr.FromInt(8080),
									},
								},
								InitialDelaySeconds: 15,
								PeriodSeconds:       5,
								TimeoutSeconds:      3,
								SuccessThreshold:    1,
								FailureThreshold:    3,
							},
							Env: []corev1.EnvVar{
								{
									Name:  "ETCD_ENDPOINTS",
									Value: opts.EtcdEndpoints,
								},
								{
									Name:  "CONSUL_ADDRESS",
									Value: opts.ConsulAddress,
								},
								{
									Name:  "JAEGER_ADDRESS",
									Value: opts.JaegerAddress,
								},
								{
									Name: "POD_NAME",
									ValueFrom: &corev1.EnvVarSource{
										FieldRef: &corev1.ObjectFieldSelector{
											FieldPath: "metadata.name",
										},
									},
								},
								{
									Name: "POD_NAMESPACE",
									ValueFrom: &corev1.EnvVarSource{
										FieldRef: &corev1.ObjectFieldSelector{
											FieldPath: "metadata.namespace",
										},
									},
								},
							},
							VolumeMounts: []corev1.VolumeMount{
								{
									Name:      "config",
									MountPath: "/etc/lightmesh",
								},
							},
						},
					},
					Volumes: []corev1.Volume{
						{
							Name: "config",
							VolumeSource: corev1.VolumeSource{
								ConfigMap: &corev1.ConfigMapVolumeSource{
									LocalObjectReference: corev1.LocalObjectReference{
										Name: "lightmesh-config",
									},
								},
							},
						},
					},
				},
			},
		},
	}
}

func GenerateService(opts *InstallOptions) *corev1.Service {
	return &corev1.Service{
		TypeMeta: metav1.TypeMeta{
			APIVersion: "v1",
			Kind:       "Service",
		},
		ObjectMeta: metav1.ObjectMeta{
			Name:      "lightmesh-control-plane",
			Namespace: opts.Namespace,
			Labels: map[string]string{
				"app.kubernetes.io/name":       "lightmesh",
				"app.kubernetes.io/component":  "control-plane",
			},
		},
		Spec: corev1.ServiceSpec{
			Type: corev1.ServiceTypeClusterIP,
			Selector: map[string]string{
				"app.kubernetes.io/name":      "lightmesh",
				"app.kubernetes.io/component": "control-plane",
			},
			Ports: []corev1.ServicePort{
				{
					Name:       "http",
					Port:       8080,
					TargetPort: intstr.FromInt(8080),
					Protocol:   corev1.ProtocolTCP,
				},
				{
					Name:       "grpc",
					Port:       15010,
					TargetPort: intstr.FromInt(15010),
					Protocol:   corev1.ProtocolTCP,
				},
				{
					Name:       "xds",
					Port:       15012,
					TargetPort: intstr.FromInt(15012),
					Protocol:   corev1.ProtocolTCP,
				},
			},
		},
	}
}

type ResourceManifest struct {
	Namespace          *corev1.Namespace
	ServiceAccount     *corev1.ServiceAccount
	ClusterRole        *rbacv1.ClusterRole
	ClusterRoleBinding *rbacv1.ClusterRoleBinding
	ConfigMap          *corev1.ConfigMap
	Deployment         *appsv1.Deployment
	Service            *corev1.Service
}

func GenerateAllResources(opts *InstallOptions) *ResourceManifest {
	return &ResourceManifest{
		Namespace:          GenerateNamespace(opts),
		ServiceAccount:     GenerateServiceAccount(opts),
		ClusterRole:        GenerateClusterRole(opts),
		ClusterRoleBinding: GenerateClusterRoleBinding(opts),
		ConfigMap:          GenerateConfigMap(opts),
		Deployment:         GenerateDeployment(opts),
		Service:            GenerateService(opts),
	}
}

func (m *ResourceManifest) ToYAML() (string, error) {
	var sb strings.Builder

	resources := []struct {
		Name string
		Obj  interface{}
	}{
		{"Namespace", m.Namespace},
		{"ServiceAccount", m.ServiceAccount},
		{"ClusterRole", m.ClusterRole},
		{"ClusterRoleBinding", m.ClusterRoleBinding},
		{"ConfigMap", m.ConfigMap},
		{"Deployment", m.Deployment},
		{"Service", m.Service},
	}

	for i, res := range resources {
		yamlData, err := sigyaml.Marshal(res.Obj)
		if err != nil {
			return "", fmt.Errorf("failed to marshal %s: %w", res.Name, err)
		}

		sb.WriteString("---\n")
		sb.WriteString("# ")
		sb.WriteString(res.Name)
		sb.WriteString("\n")
		sb.WriteString(string(yamlData))
		sb.WriteString("\n")

		if i < len(resources)-1 {
			sb.WriteString("\n")
		}
	}

	return sb.String(), nil
}
