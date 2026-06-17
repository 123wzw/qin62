package cmd

import (
	"fmt"

	"github.com/spf13/cobra"
)

var (
	Version   = "v1.0.0"
	GitCommit = "unknown"
	BuildDate = "unknown"
	GoVersion = "unknown"
)

func NewVersionCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "version",
		Short: "Print meshctl version information",
		Long:  "Print the version, git commit, build date, and Go version of meshctl.",
		RunE: func(cmd *cobra.Command, args []string) error {
			if outputFormat == "json" {
				fmt.Printf(`{
  "version": "%s",
  "gitCommit": "%s",
  "buildDate": "%s",
  "goVersion": "%s"
}
`, Version, GitCommit, BuildDate, GoVersion)
			} else if outputFormat == "yaml" {
				fmt.Printf(`version: %s
gitCommit: %s
buildDate: %s
goVersion: %s
`, Version, GitCommit, BuildDate, GoVersion)
			} else {
				fmt.Printf("meshctl version %s\n", Version)
				fmt.Printf("  Git Commit: %s\n", GitCommit)
				fmt.Printf("  Build Date: %s\n", BuildDate)
				fmt.Printf("  Go Version: %s\n", GoVersion)
			}
			return nil
		},
	}
	return cmd
}
