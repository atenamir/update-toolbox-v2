package cmd

import (
	"encoding/json"
	"fmt"

	"github.com/atenamir/update-toolbox-v2/internal/runtimeconfig"
	"github.com/spf13/cobra"
)

func newInitCmd() *cobra.Command {
	var root, output string
	c := &cobra.Command{
		Use:   "init",
		Short: "Discover a customer host and optionally generate a non-executing configuration",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			discovery, err := runtimeconfig.DiscoverCustomer(root)
			if err != nil {
				return err
			}
			if output != "" {
				cfg, err := runtimeconfig.BootstrapCustomerConfig(discovery)
				if err != nil {
					return err
				}
				if err := runtimeconfig.WriteBootstrapConfig(output, cfg); err != nil {
					return err
				}
				_, _ = fmt.Fprintln(cmd.ErrOrStderr(), "Bootstrap configuration created; update execution is disabled")
			}
			enc := json.NewEncoder(cmd.OutOrStdout())
			enc.SetIndent("", "  ")
			return enc.Encode(discovery)
		},
	}
	c.Flags().StringVar(&root, "root", "/var/www/html/baadbaan-docker", "Canonical Baadbaan installation root")
	c.Flags().StringVar(&output, "output", "", "Write a new private runtime JSON file; default is read-only discovery")
	return c
}
