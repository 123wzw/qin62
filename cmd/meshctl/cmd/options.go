package cmd

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"
	"k8s.io/client-go/util/homedir"
)

var (
	kubeconfig string
	namespace  string
	outputFormat string
)

func initGlobalFlags(rootCmd *cobra.Command) {
	rootCmd.PersistentFlags().StringVar(&kubeconfig, "kubeconfig", "", "Path to kubeconfig file")
	rootCmd.PersistentFlags().StringVarP(&namespace, "namespace", "n", "default", "Kubernetes namespace")
	rootCmd.PersistentFlags().StringVarP(&outputFormat, "output", "o", "table", "Output format (json|yaml|table)")

	if kubeconfig == "" {
		if home := homedir.HomeDir(); home != "" {
			defaultKubeconfig := filepath.Join(home, ".kube", "config")
			rootCmd.PersistentFlags().Lookup("kubeconfig").DefValue = defaultKubeconfig
			rootCmd.PersistentFlags().Set("kubeconfig", defaultKubeconfig)
		}
	}

	viper.BindPFlag("kubeconfig", rootCmd.PersistentFlags().Lookup("kubeconfig"))
	viper.BindPFlag("namespace", rootCmd.PersistentFlags().Lookup("namespace"))
	viper.BindPFlag("output", rootCmd.PersistentFlags().Lookup("output"))

	viper.SetDefault("namespace", "default")
	viper.SetDefault("output", "table")
}

func validateOutputFormat() error {
	validFormats := map[string]bool{
		"json":  true,
		"yaml":  true,
		"table": true,
	}
	if !validFormats[outputFormat] {
		return fmt.Errorf("invalid output format: %s (must be json, yaml, or table)", outputFormat)
	}
	return nil
}

func checkKubeconfig() error {
	if _, err := os.Stat(kubeconfig); os.IsNotExist(err) {
		return fmt.Errorf("kubeconfig file not found at %s", kubeconfig)
	}
	return nil
}
