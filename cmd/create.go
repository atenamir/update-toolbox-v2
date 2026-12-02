package cmd

import (
	"fmt"
	"os"

	"github.com/atenamir/update-toolbox-v2/internal/patch"
	"github.com/atenamir/update-toolbox-v2/internal/runtimeconfig"
	"github.com/spf13/cobra"
)

func newCreateCmd() *cobra.Command {
	var repoPath string
	var outputPath string
	var configPath string

	createCmd := &cobra.Command{
		Use:   "create <package.json>",
		Short: "Create an update patch archive",
		Args:  cobra.ExactArgs(1),

		RunE: func(cmd *cobra.Command, args []string) error {
			var target *runtimeconfig.Target
			if configPath != "" || os.Getenv("TOOLBOX_CONFIG") != "" {
				c, err := runtimeconfig.Load(configPath)
				if err != nil {
					return err
				}
				target = &c.Target
			}
			manifest, err := patch.CreatePatchForTarget(args[0], repoPath, outputPath, target)
			if err != nil {
				return err
			}

			fmt.Fprintln(cmd.OutOrStdout(), "Patch created:", outputPath)
			fmt.Fprintln(cmd.OutOrStdout(), "Changed files:", len(manifest.Files))
			return nil
		},
	}

	createCmd.Flags().StringVar(&repoPath, "repo", "", "Path to the Git repository")
	createCmd.Flags().StringVar(&outputPath, "output", "", "Output path for the patch archive")
	createCmd.Flags().StringVar(&configPath, "config", "", "Target platform JSON config; required for customer patches")

	_ = createCmd.MarkFlagRequired("repo")
	_ = createCmd.MarkFlagRequired("output")

	return createCmd
}
