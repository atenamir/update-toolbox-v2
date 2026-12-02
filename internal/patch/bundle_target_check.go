package patch

import (
	"archive/tar"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"os"

	"github.com/atenamir/update-toolbox-v2/internal/runtimeconfig"
)

// ReadVerifiedBundleManifest verifies the whole bundle before returning metadata.
// It is intended for inspection; real installers must use an immutable snapshot
// to avoid a file replacement between this check and the actual installation.
func ReadVerifiedBundleManifest(bundlePath string) (BundleManifest, error) {
	if err := VerifyMultiComponentPackage(bundlePath); err != nil {
		return BundleManifest{}, fmt.Errorf("verify bundle: %w", err)
	}
	file, err := os.Open(bundlePath)
	if err != nil {
		return BundleManifest{}, err
	}
	defer file.Close()
	gz, err := gzip.NewReader(file)
	if err != nil {
		return BundleManifest{}, err
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	if _, err := readBundleMetadata(tr, "package.json"); err != nil {
		return BundleManifest{}, err
	}
	data, err := readBundleMetadata(tr, "bundle-manifest.json")
	if err != nil {
		return BundleManifest{}, err
	}
	var bundle BundleManifest
	if err := json.Unmarshal(data, &bundle); err != nil {
		return BundleManifest{}, err
	}
	return bundle, nil
}

// CheckVerifiedBundleTarget checks an explicitly declared customer target;
// legacy bundles without a target are rejected for this customer-facing check.
func CheckVerifiedBundleTarget(bundlePath string, host runtimeconfig.Host) (BundleManifest, error) {
	bundle, err := ReadVerifiedBundleManifest(bundlePath)
	if err != nil {
		return BundleManifest{}, err
	}
	if bundle.Target == nil {
		return BundleManifest{}, fmt.Errorf("bundle has no OS target; legacy lab-only archive")
	}
	if err := runtimeconfig.Compatible(*bundle.Target, host); err != nil {
		return BundleManifest{}, fmt.Errorf("incompatible bundle target: %w", err)
	}
	return bundle, nil
}
