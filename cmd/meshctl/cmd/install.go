package cmd

import (
	"fmt"
	"time"

	"github.com/lightmesh/lightmesh/cmd/meshctl/pkg/k8s"
	"github.com/schollz/progressbar/v3"
	"github.com/spf13/cobra"
)

var (
	installOpts = &k8s.InstallOptions{}
	waitTimeout time.Duration
	generateYAML bool
)

func NewInstallCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "install",
		Short: "Install LightMesh control plane to Kubernetes",
		Long: `Install LightMesh control plane components to a Kubernetes cluster.

This command will create all necessary Kubernetes resources including:
- Namespace
- ServiceAccount
- ClusterRole and ClusterRoleBinding
- ConfigMap with configuration
- Deployment for control plane
- Service for control plane

You can choose to either deploy directly to the cluster or generate YAML manifests
for review or use with other tools like Helm.`,
		Example: `  # Install with default settings
  meshctl install

  # Install with custom namespace and images
  meshctl install \
    --namespace lightmesh-system \
    --control-plane-repo lightmesh/control-plane \
    --control-plane-tag v1.0.0 \
    --dataplane-image lightmesh/dataplane:v1.0.0

  # Install with external dependencies
  meshctl install \
    --etcd-endpoints etcd:2379 \
    --consul-address consul:8500 \
    --jaeger-address jaeger:14250

  # Generate YAML manifests instead of deploying
  meshctl install --mode yaml > lightmesh-install.yaml

  # Install without waiting for pods
  meshctl install --no-wait`,
		RunE: runInstall,
	}

	cmd.Flags().StringVar(&installOpts.Namespace, "namespace", "lightmesh-system", "Namespace for LightMesh control plane")
	cmd.Flags().StringVar(&installOpts.ControlPlaneRepo, "control-plane-repo", "lightmesh/control-plane", "Control plane image repository")
	cmd.Flags().StringVar(&installOpts.ControlPlaneTag, "control-plane-tag", "v1.0.0", "Control plane image tag")
	cmd.Flags().StringVar(&installOpts.DataplaneImage, "dataplane-image", "lightmesh/dataplane:v1.0.0", "Dataplane image")
	cmd.Flags().StringVar(&installOpts.EtcdEndpoints, "etcd-endpoints", "etcd:2379", "ETCD endpoints for storage")
	cmd.Flags().StringVar(&installOpts.ConsulAddress, "consul-address", "consul:8500", "Consul address for service discovery")
	cmd.Flags().StringVar(&installOpts.JaegerAddress, "jaeger-address", "jaeger:14250", "Jaeger address for tracing")
	cmd.Flags().StringVar(&installOpts.Mode, "mode", "apply", "Installation mode: apply or yaml")
	cmd.Flags().DurationVar(&waitTimeout, "timeout", 5*time.Minute, "Timeout for waiting for pods to be ready")
	cmd.Flags().Bool("no-wait", false, "Do not wait for pods to be ready")

	return cmd
}

func runInstall(cmd *cobra.Command, args []string) error {
	noWait, _ := cmd.Flags().GetBool("no-wait")

	printInfo("Starting LightMesh control plane installation")
	fmt.Println()

	if installOpts.Mode == "yaml" {
		printInfo("Generating YAML manifests")
		fmt.Println()

		client, err := k8s.NewClient(kubeconfig)
		if err != nil {
			return fmt.Errorf("failed to create k8s client: %w", err)
		}

		deployer := k8s.NewDeployer(client)
		if err := deployer.Install(installOpts); err != nil {
			return err
		}

		fmt.Println()
		printSuccess("YAML manifests generated successfully")
		return nil
	}

	client, err := k8s.NewClient(kubeconfig)
	if err != nil {
		return fmt.Errorf("failed to create k8s client: %w", err)
	}

	printInfo("Creating Kubernetes resources")
	fmt.Println()

	bar := progressbar.NewOptions(7,
		progressbar.OptionSetDescription("Installing..."),
		progressbar.OptionSetWidth(30),
		progressbar.OptionShowCount(),
		progressbar.OptionClearOnFinish(),
	)

	deployer := k8s.NewDeployer(client)
	deployer.SetWriter(&progressWriter{bar: bar})

	if err := deployer.Install(installOpts); err != nil {
		bar.Finish()
		return err
	}

	bar.Finish()
	fmt.Println()
	printSuccess("All resources created successfully")

	if !noWait {
		fmt.Println()
		printInfo("Waiting for control plane pods to be ready...")
		fmt.Println()

		waitBar := progressbar.NewOptions(-1,
			progressbar.OptionSetDescription("Waiting for pods..."),
			progressbar.OptionSpinnerType(14),
			progressbar.OptionClearOnFinish(),
		)

		waitOpts := &k8s.WaitOptions{
			Namespace: installOpts.Namespace,
			Timeout:   waitTimeout,
			Interval:  5 * time.Second,
		}

		selector := "app.kubernetes.io/component=control-plane"

		go func() {
			for {
				statuses, _ := client.GetPodStatus(waitOpts, selector)
				if len(statuses) > 0 {
					ready := 0
					for _, s := range statuses {
						if s.Ready {
							ready++
						}
					}
					waitBar.Describe(fmt.Sprintf("Waiting for pods... (%d/%d ready)", ready, len(statuses)))
				}
				time.Sleep(2 * time.Second)
			}
		}()

		if err := client.WaitForPodsReady(waitOpts, selector); err != nil {
			waitBar.Finish()
			return fmt.Errorf("timed out waiting for pods: %w", err)
		}

		waitBar.Finish()

		statuses, err := client.GetPodStatus(waitOpts, selector)
		if err == nil {
			fmt.Println()
			fmt.Println("Pod Status:")
			for _, s := range statuses {
				readyStatus := "Not Ready"
				if s.Ready {
					readyStatus = "Ready"
				}
				fmt.Printf("  - %s: %s (Restarts: %d, Age: %s)\n", s.Name, readyStatus, s.Restarts, s.Age)
			}
		}

		fmt.Println()
		printSuccess("LightMesh control plane installed successfully!")
		fmt.Println()
		printInfo("To verify the installation, run:")
		fmt.Printf("  meshctl status --namespace %s\n", installOpts.Namespace)
	}

	return nil
}

type progressWriter struct {
	bar *progressbar.ProgressBar
}

func (w *progressWriter) Write(p []byte) (n int, err error) {
	w.bar.Add(1)
	return len(p), nil
}
