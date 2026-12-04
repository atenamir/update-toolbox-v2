package cmd

import (
	"fmt"

	"github.com/atenamir/update-toolbox-v2/internal/patch"
	"github.com/spf13/cobra"
)

func newVerifyCmd() *cobra.Command {
	var configPath string
	command := &cobra.Command{
		Use:   "verify <patch.tar.gz>",
		Short: "Verify an update patch archive",
		Args:  cobra.ExactArgs(1),

		RunE: func(cmd *cobra.Command, args []string) error {
			extra, err := labProtectedPaths(configPath)
			if err != nil {
				return err
			}
			if err := patch.VerifyPatchArchiveWithPolicy(args[0], extra); err != nil {
				return err
			}
			fmt.Fprintln(cmd.OutOrStdout(), "Patch verification passed")
			return nil
		},
	}
	command.Flags().StringVar(&configPath, "config", "", "Trusted runtime configuration; defaults to TOOLBOX_CONFIG")
	return command
}
