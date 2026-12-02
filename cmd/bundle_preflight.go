package cmd

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/atenamir/update-toolbox-v2/internal/application"
	"github.com/atenamir/update-toolbox-v2/internal/runtimeconfig"
	"github.com/spf13/cobra"
)

type componentFlagMap map[string]string

func (m *componentFlagMap) String() string {
	if m == nil || *m == nil {
		return ""
	}
	values := make([]string, 0, len(*m))
	for key, value := range *m {
		values = append(values, key+"="+value)
	}
	return strings.Join(values, ",")
}
func (m *componentFlagMap) Type() string { return "component=value" }
func (m *componentFlagMap) Set(value string) error {
	pair := strings.SplitN(value, "=", 2)
	if len(pair) != 2 || strings.TrimSpace(pair[0]) == "" || strings.TrimSpace(pair[1]) == "" {
		return fmt.Errorf("expected component=value, got %q", value)
	}
	if *m == nil {
		*m = componentFlagMap{}
	}
	if _, exists := (*m)[pair[0]]; exists {
		return fmt.Errorf("duplicate component flag %q", pair[0])
	}
	(*m)[pair[0]] = pair[1]
	return nil
}

// Bundle preflight is non-mutating; it must NOT be confused with production apply.
func newBundlePreflightCmd() *cobra.Command {
	var versions componentFlagMap
	var schemes componentFlagMap
	var configPath string
	cmd := &cobra.Command{
		Use:   "bundle-preflight <bundle.tar.gz>",
		Short: "Verify Linux OS and installed component versions before an update (read-only)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := runtimeconfig.Load(configPath)
			if err != nil {
				return err
			}
			result, err := (application.Service{}).Preflight(cmd.Context(), application.PreflightRequest{
				BundlePath: args[0], VersionFiles: map[string]string(versions),
				VersionSchemes: map[string]string(schemes),
			})
			if err != nil {
				return err
			}
			if err := application.VerifyConfiguredBundleTrust(cfg, args[0], result.ArtifactSHA256); err != nil {
				return err
			}
			return json.NewEncoder(cmd.OutOrStdout()).Encode(result)
		},
	}
	cmd.Flags().StringVar(&configPath, "config", "", "Trusted runtime configuration; defaults to TOOLBOX_CONFIG")
	cmd.Flags().Var(&versions, "version-file", "Repeat: component=/absolute/path/to/installed-version.txt")
	cmd.Flags().Var(&schemes, "version-scheme", "Repeat: component=auto|semver|numeric|opaque (default auto)")
	return cmd
}
