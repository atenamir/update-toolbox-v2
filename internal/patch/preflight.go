package patch

import (
	"context"
	"fmt"
	"strings"

	toolboxversion "github.com/atenamir/update-toolbox-v2/internal/version"
)

// CheckInstalledVersion checks platform compatibility with a strict default policy.
func CheckInstalledVersion(manifest PatchManifest, versionFile string) error {
	_, err := CheckInstalledVersionWithPolicy(manifest, versionFile, toolboxversion.TransitionPolicy{})
	return err
}

// CheckInstalledVersionWithPolicy retains the existing caller-facing API.
func CheckInstalledVersionWithPolicy(manifest PatchManifest, versionFile string, policy toolboxversion.TransitionPolicy) (toolboxversion.Transition, error) {
	return CheckInstalledVersionWithContext(context.Background(), manifest, versionFile, policy)
}

// CheckInstalledVersionWithContext validates declared patch versions and checks
// that the installed platform version matches the patch source version.
// This must be called after package authentication, before mutating installation state.
func CheckInstalledVersionWithContext(ctx context.Context, manifest PatchManifest, versionFile string, policy toolboxversion.TransitionPolicy) (toolboxversion.Transition, error) {
	var empty toolboxversion.Transition
	if ctx == nil {
		return empty, fmt.Errorf("context is required")
	}
	if err := ctx.Err(); err != nil {
		return empty, err
	}

	from := strings.TrimSpace(manifest.FromVersion)
	to := strings.TrimSpace(manifest.ToVersion)
	if from == "" || to == "" {
		return empty, fmt.Errorf("patch source and target versions are required")
	}
	if _, err := toolboxversion.ValidateTransition(from, from, to, policy); err != nil {
		return empty, fmt.Errorf("invalid patch version transition: %w", err)
	}
	if strings.TrimSpace(versionFile) == "" {
		return empty, fmt.Errorf("installed platform version file path is required")
	}

	installed, err := (toolboxversion.FileSource{Path: versionFile, Scheme: policy.Scheme}).Detect(ctx)
	if err != nil {
		return empty, fmt.Errorf("detect installed platform version: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return empty, err
	}
	transition, err := toolboxversion.ValidateTransition(installed.String(), from, to, policy)
	if err != nil {
		return transition, fmt.Errorf("incompatible installed platform version: %w", err)
	}
	return transition, nil
}

// CheckInstalledComponentVersions retains the existing caller-facing API.
func CheckInstalledComponentVersions(manifest BundleManifest, versionFiles map[string]string, policies map[string]toolboxversion.TransitionPolicy) error {
	return CheckInstalledComponentVersionsWithContext(context.Background(), manifest, versionFiles, policies)
}

// CheckInstalledComponentVersionsWithContext checks version compatibility for
// the changed components in an authenticated bundle manifest.
// Never treat this function as verifying the bundle's signature or content hash.
func CheckInstalledComponentVersionsWithContext(ctx context.Context, manifest BundleManifest, versionFiles map[string]string, policies map[string]toolboxversion.TransitionPolicy) error {
	if ctx == nil {
		return fmt.Errorf("context is required")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if len(manifest.Components) == 0 {
		return fmt.Errorf("bundle must contain at least one component")
	}
	allowed := map[string]bool{
		"baadbaan": true, "technical": true, "docker": true,
		"toolbox": true, "discovery": true,
	}
	seen := make(map[string]bool, len(manifest.Components))
	for _, component := range manifest.Components {
		if err := ctx.Err(); err != nil {
			return err
		}
		name := component.Name
		if !allowed[name] {
			return fmt.Errorf("unsupported component %q", name)
		}
		if seen[name] {
			return fmt.Errorf("duplicate component %q in bundle", name)
		}
		seen[name] = true
		from := strings.TrimSpace(component.FromVersion)
		to := strings.TrimSpace(component.ToVersion)
		if from == "" || to == "" {
			return fmt.Errorf("component %q: source and target versions are required", name)
		}
		policy, ok := policies[name]
		if !ok {
			return fmt.Errorf("missing version policy for component %q", name)
		}
		if _, err := toolboxversion.ValidateTransition(from, from, to, policy); err != nil {
			return fmt.Errorf("component %q: invalid package transition: %w", name, err)
		}
		path := strings.TrimSpace(versionFiles[name])
		if path == "" {
			return fmt.Errorf("installed version file is required for component %q", name)
		}
		installed, err := (toolboxversion.FileSource{Path: path, Scheme: policy.Scheme}).Detect(ctx)
		if err != nil {
			return fmt.Errorf("detect installed version for component %q: %w", name, err)
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if _, err := toolboxversion.ValidateTransition(installed.String(), from, to, policy); err != nil {
			return fmt.Errorf("component %q: incompatible installed version: %w", name, err)
		}
	}
	return nil
}
