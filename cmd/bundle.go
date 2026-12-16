package cmd

import (
	"fmt"
	"os"
	"strings"

	"github.com/atenamir/update-toolbox-v2/internal/patch"
	"github.com/atenamir/update-toolbox-v2/internal/runtimeconfig"
	"github.com/spf13/cobra"
)

// newBundleCreateCmd generates the multi-component artifact. Package content
// is selected by V1-style package.json release history and per-component tags.
func newBundleCreateCmd() *cobra.Command {
	var configPath, outputPath string
	var baadbaanVendor, baadbaanSource, technicalVendor, technicalSource string
	var selfUpdateManifest, selfUpdateCandidate, selfUpdateSignature string
	var repos struct{ Baadbaan, Technical, Docker, Toolbox, Discovery string }
	cmd := &cobra.Command{
		Use:   "bundle-create <package.json>",
		Short: "Create a platform-targeted multi-component update bundle",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if strings.TrimSpace(configPath) == "" && os.Getenv("TOOLBOX_CONFIG") == "" &&
				(os.Getenv("TOOLBOX_TARGET_OS") == "" || os.Getenv("TOOLBOX_TARGET_ARCH") == "") {
				return fmt.Errorf("explicit customer target required through config or TOOLBOX_TARGET_OS and TOOLBOX_TARGET_ARCH")
			}
			config, err := runtimeconfig.Load(configPath)
			if err != nil {
				return err
			}
			if config.Target.OS != "linux" {
				return fmt.Errorf("customer bundles require an explicit Linux target")
			}
			releases, err := patch.LoadManifest(args[0])
			if err != nil {
				return err
			}
			paths := map[string]string{
				"baadbaan": repos.Baadbaan, "technical": repos.Technical,
				"docker": repos.Docker, "toolbox": repos.Toolbox, "discovery": repos.Discovery,
			}
			vendor := map[string]patch.VendorBuildInput{}
			for name, pair := range map[string][2]string{"baadbaan": {baadbaanSource, baadbaanVendor}, "technical": {technicalSource, technicalVendor}} {
				if pair[0] != "" || pair[1] != "" {
					vendor[name] = patch.VendorBuildInput{SourceRoot: pair[0], ArtifactDir: pair[1]}
				}
			}
			changes, err := patch.GetChangedComponents(releases)
			if err != nil {
				return err
			}
			toolboxChanged := false
			for _, change := range changes {
				toolboxChanged = toolboxChanged || change.Name == "toolbox"
			}
			selfFlags := 0
			for _, value := range []string{selfUpdateManifest, selfUpdateCandidate, selfUpdateSignature} {
				if strings.TrimSpace(value) != "" {
					selfFlags++
				}
			}
			if selfFlags != 0 && selfFlags != 3 {
				return fmt.Errorf("all self-update artifact flags must be supplied together")
			}
			if toolboxChanged && selfFlags != 3 {
				return fmt.Errorf("a changed Toolbox component requires independently signed self-update artifacts")
			}
			var buildErr error
			if selfFlags == 3 {
				buildErr = patch.BuildMultiComponentPackageWithArtifactsContext(cmd.Context(), releases, paths, outputPath, config, vendor, &patch.SelfUpdateBuildInput{ManifestPath: selfUpdateManifest, CandidatePath: selfUpdateCandidate, SignaturePath: selfUpdateSignature})
			} else {
				buildErr = patch.BuildMultiComponentPackageWithVendorConfigContext(cmd.Context(), releases, paths, outputPath, config, vendor)
			}
			if buildErr != nil {
				return buildErr
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "Bundle created: %s\nTarget: %s/%s family=%s distro=%s\n", outputPath, config.Target.OS, config.Target.Arch, config.Target.Family, config.Target.Distro)
			return err
		},
	}
	cmd.Flags().StringVar(&configPath, "config", "", "Target platform JSON config; defaults to TOOLBOX_CONFIG")
	cmd.Flags().StringVar(&outputPath, "output", "", "Output bundle path")
	cmd.Flags().StringVar(&repos.Baadbaan, "repo-baadbaan", "", "Baadbaan Git repository path")
	cmd.Flags().StringVar(&repos.Technical, "repo-technical", "", "Technical Git repository path")
	cmd.Flags().StringVar(&repos.Docker, "repo-docker", "", "Docker Git repository path")
	cmd.Flags().StringVar(&repos.Toolbox, "repo-toolbox", "", "Toolbox Git repository path")
	cmd.Flags().StringVar(&repos.Discovery, "repo-discovery", "", "Discovery Git repository path")
	cmd.Flags().StringVar(&baadbaanSource, "vendor-source-baadbaan", "", "Prepared source Composer tree (absolute path)")
	cmd.Flags().StringVar(&baadbaanVendor, "vendor-baadbaan", "", "Signed target vendor artifact directory (absolute path)")
	cmd.Flags().StringVar(&technicalSource, "vendor-source-technical", "", "Prepared source Composer tree (absolute path)")
	cmd.Flags().StringVar(&technicalVendor, "vendor-technical", "", "Signed target vendor artifact directory (absolute path)")
	cmd.Flags().StringVar(&selfUpdateManifest, "self-update-manifest", "", "Signed self-update release manifest for a changed Toolbox component")
	cmd.Flags().StringVar(&selfUpdateCandidate, "self-update-candidate", "", "Target-platform update-toolbox binary")
	cmd.Flags().StringVar(&selfUpdateSignature, "self-update-signature", "", "Detached Ed25519 self-update signature")
	_ = cmd.MarkFlagRequired("output")
	return cmd
}

func newBundleVerifyCmd() *cobra.Command {
	var configPath string
	command := &cobra.Command{
		Use:   "bundle-verify <bundle.tar.gz>",
		Short: "Verify the archive structure and hashes of a multi-component bundle",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := runtimeconfig.Load(configPath)
			if err != nil {
				return err
			}
			if err := patch.VerifyMultiComponentPackageWithPolicy(args[0], cfg.ProtectedPaths); err != nil {
				return err
			}
			_, err = fmt.Fprintln(cmd.OutOrStdout(), "Bundle structural and SHA256 verification passed")
			return err
		},
	}
	command.Flags().StringVar(&configPath, "config", "", "Trusted runtime configuration; defaults to TOOLBOX_CONFIG")
	return command
}

// newBundleTargetCheckCmd checks bundle OS compatibility on the local server.
// It performs no installation and does not check installed component versions.
func newBundleTargetCheckCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "bundle-target-check <bundle.tar.gz>",
		Short: "Verify a multi-component bundle and compare its target with this host",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			host := runtimeconfig.DetectHost()
			_, err := patch.CheckVerifiedBundleTarget(args[0], host)
			if err != nil {
				return err
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "Bundle targets this host: %s/%s family=%s distro=%s\n", host.OS, host.Arch, host.Family, host.Distro)
			return err
		},
	}
}
