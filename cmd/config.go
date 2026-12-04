package cmd

import (
	"encoding/json"
	"fmt"

	"github.com/atenamir/update-toolbox-v2/internal/runtimeconfig"
	"github.com/spf13/cobra"
)

// newConfigCmd makes shared runtime settings inspectable from the CLI.
// It does not execute OS commands or install patches.
func newConfigCmd() *cobra.Command {
	var path string
	root := &cobra.Command{
		Use:   "config",
		Short: "Validate runtime configuration and inspect the execution host",
	}
	root.PersistentFlags().StringVar(&path, "file", "", "Runtime JSON file (defaults to TOOLBOX_CONFIG)")
	root.AddCommand(&cobra.Command{
		Use:   "check",
		Short: "Load and validate JSON plus environment overrides",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := runtimeconfig.Load(path)
			if err != nil {
				return err
			}
			// Do not print arbitrary command arguments: they may contain sensitive values.
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "Configuration valid: target=%s/%s distro=%s backup_dir=%s max_parallel=%d\n", c.Target.OS, c.Target.Arch, c.Target.Distro, c.BackupDir, c.MaxParallel)
			return err
		},
	})
	root.AddCommand(&cobra.Command{
		Use:   "check-host",
		Short: "Verify the configured patch target matches this host",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := runtimeconfig.Load(path)
			if err != nil {
				return err
			}
			h := runtimeconfig.DetectHost()
			if err := runtimeconfig.Compatible(c.Target, h); err != nil {
				return err
			}
			_, err = fmt.Fprintln(cmd.OutOrStdout(), "Configured target matches this host")
			return err
		},
	})
	root.AddCommand(&cobra.Command{
		Use:   "host",
		Short: "Show detected local OS, architecture and Linux distribution",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			h := runtimeconfig.DetectHost()
			return json.NewEncoder(cmd.OutOrStdout()).Encode(h)
		},
	})
	return root
}
