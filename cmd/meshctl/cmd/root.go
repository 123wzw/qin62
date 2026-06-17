package cmd

import (
	"fmt"
	"os"

	"github.com/fatih/color"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

var rootCmd = &cobra.Command{
	Use:   "meshctl",
	Short: "LightMesh service mesh control plane CLI",
	Long: `meshctl is a command-line interface for managing LightMesh service mesh.
It provides commands for installing the control plane, managing traffic,
viewing proxy configurations, and monitoring mesh status.`,
	Example: `  # Install LightMesh control plane
  meshctl install --namespace lightmesh-system

  # View proxy configuration
  meshctl proxy-config my-pod --type lds

  # Shift traffic from v1 to v2
  meshctl traffic-shift my-service --from v1 --to v2 --weight 50

  # Check mesh status
  meshctl status

  # Uninstall LightMesh
  meshctl uninstall`,
	SilenceErrors: true,
	SilenceUsage:  true,
	PersistentPreRunE: func(cmd *cobra.Command, args []string) error {
		if err := validateOutputFormat(); err != nil {
			return err
		}
		if cmd.Name() != "version" && cmd.Name() != "completion" {
			if err := checkKubeconfig(); err != nil {
				return err
			}
		}
		return nil
	},
}

func Execute() error {
	return rootCmd.Execute()
}

func init() {
	cobra.OnInitialize(initConfig)

	initGlobalFlags(rootCmd)

	rootCmd.AddCommand(NewVersionCmd())
	rootCmd.AddCommand(NewInstallCmd())
	rootCmd.AddCommand(NewUninstallCmd())
	rootCmd.AddCommand(NewProxyConfigCmd())
	rootCmd.AddCommand(NewTrafficShiftCmd())
	rootCmd.AddCommand(NewStatusCmd())
	rootCmd.AddCommand(NewLogsCmd())
	rootCmd.AddCommand(NewCompletionCmd())
}

func initConfig() {
	viper.SetEnvPrefix("MESHCTL")
	viper.AutomaticEnv()

	if err := viper.ReadInConfig(); err == nil {
		fmt.Fprintf(os.Stderr, "Using config file: %s\n", viper.ConfigFileUsed())
	}
}

func NewCompletionCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "completion [bash|zsh|fish|powershell]",
		Short: "Generate shell completion script",
		Long: `Generate shell completion script for meshctl.

To load completions:

Bash:
  $ source <(meshctl completion bash)

  # To load completions for each session, execute once:
  # Linux:
  $ meshctl completion bash > /etc/bash_completion.d/meshctl
  # macOS:
  $ meshctl completion bash > /usr/local/etc/bash_completion.d/meshctl

Zsh:
  # If shell completion is not already enabled in your environment,
  # you will need to enable it.  You can execute the following once:

  $ echo "autoload -U compinit; compinit" >> ~/.zshrc

  # To load completions for each session, execute once:
  $ meshctl completion zsh > "${fpath[1]}/_meshctl"

Fish:
  $ meshctl completion fish | source

  # To load completions for each session, execute once:
  $ meshctl completion fish > ~/.config/fish/completions/meshctl.fish

PowerShell:
  PS> meshctl completion powershell | Out-String | Invoke-Expression

  # To load completions for every new session, run:
  PS> meshctl completion powershell > meshctl.ps1
  # and source this file from your PowerShell profile.
`,
		DisableFlagsInUseLine: true,
		ValidArgs:             []string{"bash", "zsh", "fish", "powershell"},
		Args:                  cobra.ExactValidArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			switch args[0] {
			case "bash":
				return cmd.Root().GenBashCompletion(os.Stdout)
			case "zsh":
				return cmd.Root().GenZshCompletion(os.Stdout)
			case "fish":
				return cmd.Root().GenFishCompletion(os.Stdout, true)
			case "powershell":
				return cmd.Root().GenPowerShellCompletionWithDesc(os.Stdout)
			}
			return nil
		},
	}
}

func printSuccess(msg string) {
	green := color.New(color.FgGreen, color.Bold).SprintFunc()
	fmt.Printf("%s %s\n", green("✓"), msg)
}

func printWarning(msg string) {
	yellow := color.New(color.FgYellow, color.Bold).SprintFunc()
	fmt.Printf("%s %s\n", yellow("!"), msg)
}

func printError(msg string) {
	red := color.New(color.FgRed, color.Bold).SprintFunc()
	fmt.Printf("%s %s\n", red("✗"), msg)
}

func printInfo(msg string) {
	cyan := color.New(color.FgCyan, color.Bold).SprintFunc()
	fmt.Printf("%s %s\n", cyan("ℹ"), msg)
}
