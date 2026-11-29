package patch

import (
	"fmt"
	"os"
	"strings"
)

// CheckInstalledVersion checks whether the installed
// version matches the source version required by a patch.
func CheckInstalledVersion(
	manifest PatchManifest,
	versionFile string,
) error {

	// Validate patch versions before reading installation state.
	fromVersion := strings.TrimSpace(manifest.FromVersion)
	toVersion := strings.TrimSpace(manifest.ToVersion)

	if fromVersion == "" || toVersion == "" {
		return fmt.Errorf("patch versions are required")
	}

	if fromVersion == toVersion {
		return fmt.Errorf("source and target versions must differ")
	}

	if strings.TrimSpace(versionFile) == "" {
		return fmt.Errorf("installed version file path is required")
	}

	data, err := os.ReadFile(versionFile)
	if err != nil {
		return fmt.Errorf("read installed version: %w", err)
	}

	installed := strings.TrimSpace(string(data))

	if installed == "" {
		return fmt.Errorf(
			"installed version file %q is empty",
			versionFile,
		)
	}

	if installed != fromVersion {
		return fmt.Errorf(
			"patch requires version %q, installed version is %q",
			fromVersion,
			installed,
		)
	}

	return nil
}
