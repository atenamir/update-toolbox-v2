package cmd

import (
	"fmt"

	"github.com/atenamir/update-toolbox-v2/internal/patch"
	"github.com/spf13/cobra"
)

func newRecoverCmd() *cobra.Command {
	var configPath string
	command := &cobra.Command{
		Use:   "recover <updated-install-dir> <backup-dir>",
		Short: "Recover a lab installation from backup",
		Args:  cobra.ExactArgs(2),

		RunE: func(cmd *cobra.Command, args []string) error {
			extra, err := labProtectedPaths(configPath)
			if err != nil {
				return err
			}
			recoveredDir, err := patch.RecoverPatchToCopyWithPolicy(
				args[0],
				args[1], extra,
			)
			if err != nil {
				return err
			}

			_, err = fmt.Fprintln(
				cmd.OutOrStdout(),
				"Recovered installation:", recoveredDir,
			)

			return err
		},
	}
	command.Flags().StringVar(&configPath, "config", "", "Trusted runtime configuration; defaults to TOOLBOX_CONFIG")
	return command
}
