package cmd

import (
	"encoding/json"
	"errors"
	"os"

	"github.com/atenamir/update-toolbox-v2/internal/application"
	"github.com/atenamir/update-toolbox-v2/internal/runtimeconfig"
	"github.com/spf13/cobra"
)

// This test-only command cannot run on customer Linux hosts. It proves that
// configured commands, no-downgrade preflight, backup integrity, journal,
// and lock can be orchestrated on an isolated WSL development machine.
func newWorkflowLabCmd() *cobra.Command {
	var configPath, component, backupDir string
	var versions, schemes componentFlagMap
	var ack bool
	command := &cobra.Command{
		Use:   "run-lab <bundle.tar.gz>",
		Short: "Run configured commands in isolated WSL only, requiring backup and lock",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if !ack || os.Getenv("TOOLBOX_ALLOW_LAB_EXEC") != "1" {
				return errors.New("lab execution requires --ack-lab and TOOLBOX_ALLOW_LAB_EXEC=1")
			}
			if component == "" || backupDir == "" || len(versions) == 0 {
				return errors.New("--component, --backup, and --version-file are required")
			}
			cfg, err := runtimeconfig.Load(configPath)
			if err != nil {
				return err
			}
			result, err := (application.Service{}).RunLabWorkflow(cmd.Context(), cfg, application.LabWorkflowRequest{
				Workflow: application.WorkflowPlanRequest{
					Component: component, Preflight: application.PreflightRequest{
						BundlePath: args[0], VersionFiles: map[string]string(versions),
						VersionSchemes: map[string]string(schemes),
					},
				},
				BackupDir: backupDir,
			})
			if err != nil {
				return err
			}
			return json.NewEncoder(cmd.OutOrStdout()).Encode(struct {
				Mode   string `json:"mode"`
				Result any    `json:"result"`
			}{Mode: "wsl-lab-commands-only", Result: result})
		},
	}
	command.Flags().StringVar(&configPath, "config", "", "Trusted JSON runtime configuration")
	command.Flags().StringVar(&component, "component", "", "Updated service component")
	command.Flags().StringVar(&backupDir, "backup", "", "Verified complete lab service backup directory")
	command.Flags().Var(&versions, "version-file", "Repeat: component=/path/to/version.txt")
	command.Flags().Var(&schemes, "version-scheme", "Repeat: component=auto|semver|numeric|opaque")
	command.Flags().BoolVar(&ack, "ack-lab", false, "Explicitly acknowledge isolated WSL lab command execution")
	return command
}
