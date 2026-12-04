package cmd

import "github.com/atenamir/update-toolbox-v2/internal/runtimeconfig"

// Standalone patch commands are lab tools and cannot establish a trusted
// component identity. Apply the union of all configured protected paths.
func labProtectedPaths(configPath string) ([]string, error) {
	cfg, err := runtimeconfig.Load(configPath)
	if err != nil {
		return nil, err
	}
	return cfg.AllProtectedPaths(), nil
}
