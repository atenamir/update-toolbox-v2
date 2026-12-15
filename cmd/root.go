package cmd

import (
	"context"
	"github.com/spf13/cobra"
)

// ===================== newRootCmd creates the root command=======================
func newRootCmd() *cobra.Command {
	rootCmd := &cobra.Command{
		Use:   "update-toolbox",
		Short: "Secure software update and recovery toolkit",
		Long: `Update Toolbox V2 is a CLI application
for generating update packages, validating
deployments, applying updates, and recovering
from failed update operations.`,

		//--- Error handling settings ---
		SilenceErrors: true,
		SilenceUsage:  true,
	}

	rootCmd.AddCommand(newVersionCmd())
	rootCmd.AddCommand(newConfigCmd())
	rootCmd.AddCommand(newInitCmd())
	rootCmd.AddCommand(newPatchCmd())
	rootCmd.AddCommand(newProductionUpdateCmd())
	rootCmd.AddCommand(newServeCmd())
	rootCmd.AddCommand(newWorkflowCmd())
	rootCmd.AddCommand(newOperationCmd())
	rootCmd.AddCommand(newLogsCmd())
	rootCmd.AddCommand(newSelfUpdateCmd())
	rootCmd.AddCommand(newOrganizationCmd())
	rootCmd.AddCommand(newServiceBackupLabCmd())
	return rootCmd
}

// ====================== Execute builds and runs the CLI =======================
func Execute() error {
	return ExecuteContext(context.Background())
}

func ExecuteContext(ctx context.Context) error {
	return newRootCmd().ExecuteContext(ctx)
}
