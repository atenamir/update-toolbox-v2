package cmd

import (
	"fmt"

	"github.com/atenamir/update-toolbox-v2/internal/patch"
	"github.com/spf13/cobra"
)

func newComponentsCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "components <package.json>",
		Short: "Show components that require updates",
		Args:  cobra.ExactArgs(1),

		RunE: func(cmd *cobra.Command, args []string) error {
			manifests, err := patch.LoadManifest(args[0])
			if err != nil {
				return err
			}

			changes, err := patch.GetChangedComponents(manifests)
			if err != nil {
				return err
			}

			if len(changes) == 0 {
				_, err = fmt.Fprintln(
					cmd.OutOrStdout(),
					"No component changes",
				)
				return err
			}

			for _, change := range changes {
				if _, err := fmt.Fprintf(
					cmd.OutOrStdout(),
					"%s: %s -> %s\n",
					change.Name,
					change.FromVersion,
					change.ToVersion,
				); err != nil {
					return err
				}
			}

			return nil
		},
	}
}
