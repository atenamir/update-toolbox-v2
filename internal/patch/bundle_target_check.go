package patch

import (
	"archive/tar"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/atenamir/update-toolbox-v2/internal/runtimeconfig"
)

// ReadVerifiedBundleManifest verifies the whole bundle before returning metadata.
// It is intended for inspection; real installers must use an immutable snapshot
// to avoid a file replacement between this check and the actual installation.
func ReadVerifiedBundleManifest(bundlePath string) (BundleManifest, error) {
	bundle, _, err := ReadVerifiedBundleIdentity(bundlePath)
	return bundle, err
}

// ReadVerifiedBundleIdentity returns the manifest and SHA256 of the same verified private snapshot.
func ReadVerifiedBundleIdentity(bundlePath string) (BundleManifest, string, error) {
	snapshot, cleanup, err := CaptureBundleSnapshot(bundlePath)
	if err != nil {
		return BundleManifest{}, "", err
	}
	defer cleanup()
	return readBundleIdentity(snapshot)
}

// CaptureBundleSnapshot gives the caller a private, bounded artifact copy.
// The caller owns its lifetime and must verify it before any execution.
func CaptureBundleSnapshot(bundlePath string) (string, func(), error) {
	return CaptureBundleSnapshotIn("", bundlePath)
}

// CaptureBundleSnapshotIn places the private snapshot under an operator-owned directory.
func CaptureBundleSnapshotIn(parent, bundlePath string) (string, func(), error) {
	workdir, err := os.MkdirTemp(parent, "toolbox-bundle-inspection-*")
	if err != nil {
		return "", nil, err
	}
	cleanup := func() { _ = os.RemoveAll(workdir) }
	snapshot := filepath.Join(workdir, "verified-bundle.tar.gz")
	if err := copyBundleForInspection(bundlePath, snapshot); err != nil {
		cleanup()
		return "", nil, fmt.Errorf("capture bundle for inspection: %w", err)
	}
	return snapshot, cleanup, nil
}

func readBundleIdentity(snapshot string) (BundleManifest, string, error) {
	if err := VerifyMultiComponentPackage(snapshot); err != nil {
		return BundleManifest{}, "", fmt.Errorf("verify bundle snapshot: %w", err)
	}
	file, err := os.Open(snapshot)
	if err != nil {
		return BundleManifest{}, "", err
	}
	defer file.Close()
	gz, err := gzip.NewReader(file)
	if err != nil {
		return BundleManifest{}, "", err
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	if _, err := readBundleMetadata(tr, "package.json"); err != nil {
		return BundleManifest{}, "", err
	}
	data, err := readBundleMetadata(tr, "bundle-manifest.json")
	if err != nil {
		return BundleManifest{}, "", err
	}
	var bundle BundleManifest
	if err := json.Unmarshal(data, &bundle); err != nil {
		return BundleManifest{}, "", err
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return BundleManifest{}, "", err
	}
	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return BundleManifest{}, "", err
	}
	return bundle, hex.EncodeToString(hash.Sum(nil)), nil
}

// CheckVerifiedBundleTarget checks an explicitly declared customer target;
// legacy bundles without a target are rejected for this customer-facing check.
func CheckVerifiedBundleTarget(bundlePath string, host runtimeconfig.Host) (BundleManifest, error) {
	bundle, _, err := CheckVerifiedBundleTargetIdentity(bundlePath, host)
	return bundle, err
}

// CheckVerifiedBundleTargetIdentity binds target validation to the verified snapshot digest.
func CheckVerifiedBundleTargetIdentity(bundlePath string, host runtimeconfig.Host) (BundleManifest, string, error) {
	bundle, digest, err := ReadVerifiedBundleIdentity(bundlePath)
	if err != nil {
		return BundleManifest{}, "", err
	}
	if bundle.Target == nil {
		return BundleManifest{}, "", fmt.Errorf("bundle has no OS target; legacy lab-only archive")
	}
	if err := runtimeconfig.Compatible(*bundle.Target, host); err != nil {
		return BundleManifest{}, "", fmt.Errorf("incompatible bundle target: %w", err)
	}
	return bundle, digest, nil
}

// copyBundleForInspection bounds memory and refuses links/special entries.
// It copies into a private destination and checks that source size stayed fixed.
func copyBundleForInspection(sourcePath, destinationPath string) error {
	info, err := os.Lstat(sourcePath)
	if err != nil {
		return err
	}
	const maxBundleInputBytes int64 = 64 << 30
	if !info.Mode().IsRegular() || info.Size() < 1 || info.Size() > maxBundleInputBytes {
		return fmt.Errorf("bundle source must be a nonempty regular file within size limit")
	}
	source, err := os.Open(sourcePath)
	if err != nil {
		return err
	}
	defer source.Close()
	opened, err := source.Stat()
	if err != nil {
		return err
	}
	if !opened.Mode().IsRegular() || !os.SameFile(info, opened) {
		return fmt.Errorf("bundle changed during open")
	}
	output, err := os.OpenFile(destinationPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, copyErr := io.CopyN(output, source, opened.Size())
	var extra [1]byte
	n, extraErr := source.Read(extra[:])
	syncErr := output.Sync()
	closeErr := output.Close()
	if copyErr != nil {
		return copyErr
	}
	if n != 0 || extraErr != io.EOF {
		return fmt.Errorf("bundle changed during copy")
	}
	if syncErr != nil {
		return syncErr
	}
	return closeErr
}
