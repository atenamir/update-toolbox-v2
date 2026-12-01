package cmd

import (
	"fmt"

	"github.com/atenamir/update-toolbox-v2/internal/patch"
	"github.com/spf13/cobra"
)

func newRecoverCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "recover <updated-install-dir> <backup-dir>",
		Short: "Recover a lab installation from backup",
		Args:  cobra.ExactArgs(2),

		RunE: func(cmd *cobra.Command, args []string) error {
			recoveredDir, err := patch.RecoverPatchToCopy(
				args[0],
				args[1],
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
}
