package cmd

import (
	"encoding/json"
	"fmt"

	"github.com/atenamir/update-toolbox-v2/internal/application"
	"github.com/atenamir/update-toolbox-v2/internal/runtimeconfig"
	"github.com/spf13/cobra"
)

// newWorkflowCmd exposes only a preflight-gated command PLAN.
// It cannot execute customer commands, mutate services or bypass downgrades.
func newWorkflowCmd() *cobra.Command {
	var configPath, component string
	var versions, schemes componentFlagMap
	root := &cobra.Command{
		Use:   "workflow",
		Short: "Inspect JSON-configured V1-aligned service command workflows",
	}
	plan := &cobra.Command{
		Use:   "plan <bundle.tar.gz>",
		Short: "Verify target and installed versions, then show configured commands",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if component == "" {
				return fmt.Errorf("--component is required")
			}
			if len(versions) == 0 {
				return fmt.Errorf("--version-file must be supplied for changed components")
			}
			cfg, err := runtimeconfig.Load(configPath)
			if err != nil {
				return err
			}
			result, err := (application.Service{}).PlanWorkflow(cmd.Context(), cfg, application.WorkflowPlanRequest{
				Preflight: application.PreflightRequest{
					BundlePath: args[0], VersionFiles: map[string]string(versions),
					VersionSchemes: map[string]string(schemes),
				},
				Component: component,
			})
			if err != nil {
				return err
			}
			return json.NewEncoder(cmd.OutOrStdout()).Encode(result)
		},
	}
	plan.Flags().StringVar(&configPath, "config", "", "Trusted JSON runtime configuration (or TOOLBOX_CONFIG)")
	plan.Flags().StringVar(&component, "component", "", "Changed component: baadbaan|technical|docker|toolbox|discovery")
	plan.Flags().Var(&versions, "version-file", "Repeat: component=/path/to/version.txt")
	plan.Flags().Var(&schemes, "version-scheme", "Repeat: component=auto|semver|numeric|opaque")
	_ = plan.MarkFlagRequired("component")
	root.AddCommand(plan)
	root.AddCommand(newWorkflowLabCmd())
	root.AddCommand(newStagingUpdateCmd())
	return root
}
