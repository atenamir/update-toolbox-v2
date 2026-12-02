package api

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/atenamir/update-toolbox-v2/internal/application"
	"github.com/atenamir/update-toolbox-v2/internal/runtimeconfig"
)

// enforcePreflightScope prevents authenticated API callers from probing
// arbitrary host version files or bundle locations. The operator pins both
// to trusted local filesystem paths in the server's JSON configuration.
func enforcePreflightScope(cfg *runtimeconfig.Config, r application.PreflightRequest) error {
	if cfg == nil {
		return nil
	} // legacy handler for in-process test callers.
	if cfg.BundleRoot == "" || len(cfg.VersionFiles) == 0 {
		return errors.New("API requires configured bundle_root and version_files inventory")
	}
	root, err := filepath.EvalSymlinks(cfg.BundleRoot)
	if err != nil {
		return fmt.Errorf("resolve bundle root: %w", err)
	}
	rootInfo, err := os.Stat(root)
	if err != nil || !rootInfo.IsDir() {
		return errors.New("trusted bundle root must be a directory")
	}
	bundle, err := filepath.EvalSymlinks(r.BundlePath)
	if err != nil {
		return fmt.Errorf("resolve bundle: %w", err)
	}
	relative, err := filepath.Rel(root, bundle)
	if err != nil || !filepath.IsLocal(relative) || relative == "." {
		return errors.New("bundle must be a file inside the approved root")
	}
	bundleInfo, err := os.Stat(bundle)
	if err != nil {
		return err
	}
	if !bundleInfo.Mode().IsRegular() {
		return errors.New("bundle must be regular file")
	}
	for component, requested := range r.VersionFiles {
		approved, ok := cfg.VersionFiles[component]
		if !ok {
			return fmt.Errorf("unapproved component version file %q", component)
		}
		actual, err := filepath.EvalSymlinks(requested)
		if err != nil {
			return err
		}
		expected, err := filepath.EvalSymlinks(approved)
		if err != nil {
			return err
		}
		if actual != expected {
			return fmt.Errorf("version path for %q is not operator-approved", component)
		}
		info, err := os.Stat(actual)
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("version for %q is not a regular file", component)
		}
	}
	return nil
}
