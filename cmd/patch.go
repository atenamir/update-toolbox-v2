package cmd

import "github.com/spf13/cobra"

// ================ patchCmd groups commands for managing update patches =================
func newPatchCmd() *cobra.Command {
	patchCmd := &cobra.Command{
		Use:   "patch",
		Short: "manage update patches",
		Long: `Manage update packages used by Update Toolbox.
Available operations include creating and verifying update packages.`,
	}
	patchCmd.AddCommand(newCreateCmd())
	patchCmd.AddCommand(newVerifyCmd())
	patchCmd.AddCommand(newPreflightCmd())
	patchCmd.AddCommand(newBackupCmd())
	patchCmd.AddCommand(newApplyCmd())
	patchCmd.AddCommand(newRecoverCmd())
	patchCmd.AddCommand(newComponentsCmd())
	patchCmd.AddCommand(newBundleCreateCmd())
	patchCmd.AddCommand(newBundleVerifyCmd())
	patchCmd.AddCommand(newBundleSignCmd(), newBundleSignatureVerifyCmd(), newSigningKeyCmd(), newBundleSealCmd())
	patchCmd.AddCommand(newBundleTargetCheckCmd())
	patchCmd.AddCommand(newBundlePreflightCmd())
	patchCmd.AddCommand(newVendorCreateCmd(), newVendorExtractCmd())

	return patchCmd
}
