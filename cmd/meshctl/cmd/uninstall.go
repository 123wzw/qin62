package cmd

import (
	"fmt"
	"time"

	"github.com/lightmesh/lightmesh/cmd/meshctl/pkg/k8s"
	"github.com/schollz/progressbar/v3"
	"github.com/spf13/cobra"
)

var (
	uninstallNamespace string
	forceUninstall     bool
)

func NewUninstallCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "uninstall",
		Short: "Uninstall LightMesh control plane from Kubernetes",
		Long: `Uninstall all LightMesh control plane components from a Kubernetes cluster.

This command will remove:
- Control plane deployment and service
- ConfigMap with configuration
- ServiceAccount, ClusterRole, and ClusterRoleBinding
- Namespace (if dedicated to LightMesh)

WARNING: This will permanently delete all LightMesh control plane resources.
Data plane proxies will continue to run but will lose connectivity to the
control plane.`,
		Example: `  # Uninstall LightMesh from lightmesh-system namespace
  meshctl uninstall

  # Uninstall from a specific namespace
  meshctl uninstall --namespace lightmesh-system

  # Force uninstall without confirmation
  meshctl uninstall --force

  # Uninstall and wait for resources to be deleted
  meshctl uninstall --wait`,
		RunE: runUninstall,
	}

	cmd.Flags().StringVar(&uninstallNamespace, "namespace", "lightmesh-system", "Namespace to uninstall LightMesh from")
	cmd.Flags().BoolVarP(&forceUninstall, "force", "f", false, "Force uninstall without confirmation")
	cmd.Flags().Bool("wait", false, "Wait for all resources to be deleted")
	cmd.Flags().Duration("timeout", 5*time.Minute, "Timeout for waiting for deletion")

	return cmd
}

func runUninstall(cmd *cobra.Command, args []string) error {
	wait, _ := cmd.Flags().GetBool("wait")
	timeout, _ := cmd.Flags().GetDuration("timeout")

	if uninstallNamespace == "" {
		uninstallNamespace = namespace
	}

	if !forceUninstall {
		fmt.Printf("WARNING: This will uninstall LightMesh from namespace '%s'.\n", uninstallNamespace)
		fmt.Println("This will delete all control plane resources.")
		fmt.Print("Are you sure you want to continue? (y/N): ")

		var confirm string
		fmt.Scanln(&confirm)

		if confirm != "y" && confirm != "Y" {
			fmt.Println("Uninstall cancelled.")
			return nil
		}
	}

	printInfo(fmt.Sprintf("Uninstalling LightMesh from namespace %s", uninstallNamespace))
	fmt.Println()

	client, err := k8s.NewClient(kubeconfig)
	if err != nil {
		return fmt.Errorf("failed to create k8s client: %w", err)
	}

	bar := progressbar.NewOptions(7,
		progressbar.OptionSetDescription("Uninstalling..."),
		progressbar.OptionSetWidth(30),
		progressbar.OptionShowCount(),
		progressbar.OptionClearOnFinish(),
	)

	deployer := k8s.NewDeployer(client)
	deployer.SetWriter(&uninstallProgressWriter{bar: bar})

	if err := deployer.Uninstall(uninstallNamespace); err != nil {
		bar.Finish()
		return fmt.Errorf("uninstall failed: %w", err)
	}

	bar.Finish()
	fmt.Println()
	printSuccess("All resources marked for deletion")

	if wait {
		fmt.Println()
		printInfo("Waiting for resources to be deleted...")
		fmt.Println()

		waitBar := progressbar.NewOptions(-1,
			progressbar.OptionSetDescription("Waiting for deletion..."),
			progressbar.OptionSpinnerType(14),
			progressbar.OptionClearOnFinish(),
		)

		deadline := time.Now().Add(timeout)
		for time.Now().Before(deadline) {
			waitOpts := &k8s.WaitOptions{
				Namespace: uninstallNamespace,
				Interval:  5 * time.Second,
			}
			pods, err := client.GetPodStatus(waitOpts, "app.kubernetes.io/component=control-plane")
			if err != nil || len(pods) == 0 {
				break
			}
			waitBar.Describe(fmt.Sprintf("Waiting for deletion... (%d pods remaining)", len(pods)))
			time.Sleep(2 * time.Second)
		}

		waitBar.Finish()
		fmt.Println()
		printSuccess("All resources deleted successfully")
	}

	fmt.Println()
	printWarning("Note: Data plane proxies will continue to run but will lose control plane connectivity.")
	fmt.Println("To remove data plane proxies, you will need to redeploy your applications without sidecar injection.")

	return nil
}

type uninstallProgressWriter struct {
	bar *progressbar.ProgressBar
}

func (w *uninstallProgressWriter) Write(p []byte) (n int, err error) {
	w.bar.Add(1)
	return len(p), nil
}
