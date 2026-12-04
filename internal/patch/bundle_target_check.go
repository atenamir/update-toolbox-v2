package patch

import (
	"context"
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
	return readVerifiedBundleIdentityWithPolicy(bundlePath, nil)
}

func readVerifiedBundleIdentityWithPolicy(bundlePath string, protected map[string][]string) (BundleManifest, string, error) {
	snapshot, cleanup, err := CaptureBundleSnapshot(bundlePath)
	if err != nil {
		return BundleManifest{}, "", err
	}
	defer cleanup()
	return readBundleIdentityWithPolicy(snapshot, protected)
}

// CaptureBundleSnapshot gives the caller a private, bounded artifact copy.
// The caller owns its lifetime and must verify it before any execution.
func CaptureBundleSnapshot(bundlePath string) (string, func(), error) {
	return CaptureBundleSnapshotInContext(context.Background(), "", bundlePath)
}

// CaptureBundleSnapshotIn places the private snapshot under an operator-owned directory.
func CaptureBundleSnapshotIn(parent, bundlePath string) (string, func(), error) {
	return CaptureBundleSnapshotInContext(context.Background(), parent, bundlePath)
}

func CaptureBundleSnapshotInContext(ctx context.Context, parent, bundlePath string) (string, func(), error) {
	if ctx == nil {
		return "", nil, fmt.Errorf("context required")
	}
	if err := ctx.Err(); err != nil {
		return "", nil, err
	}
	workdir, err := os.MkdirTemp(parent, "toolbox-bundle-inspection-*")
	if err != nil {
		return "", nil, err
	}
	cleanup := func() { _ = os.RemoveAll(workdir) }
	snapshot := filepath.Join(workdir, "verified-bundle.tar.gz")
	if err := copyBundleForInspectionContext(ctx, bundlePath, snapshot); err != nil {
		cleanup()
		return "", nil, fmt.Errorf("capture bundle for inspection: %w", err)
	}
	return snapshot, cleanup, nil
}

func readBundleIdentity(snapshot string) (BundleManifest, string, error) {
	return readBundleIdentityWithPolicy(snapshot, nil)
}

func readBundleIdentityWithPolicy(snapshot string, protected map[string][]string) (BundleManifest, string, error) {
	return readBundleIdentityContext(context.Background(), snapshot, protected)
}

func readBundleIdentityContext(ctx context.Context, snapshot string, protected map[string][]string) (BundleManifest, string, error) {
	if err := VerifyMultiComponentPackageContext(ctx, snapshot, protected); err != nil {
		return BundleManifest{}, "", fmt.Errorf("verify bundle snapshot: %w", err)
	}
	stream, err := openBoundedArchiveContext(ctx, snapshot, maxBundleContentSize+maxTarOverheadBytes)
	if err != nil {
		return BundleManifest{}, "", err
	}
	defer stream.Close()
	tr := stream.tar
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
	digest, err := HashBundleSnapshot(ctx, snapshot)
	if err != nil {
		return BundleManifest{}, "", err
	}
	return bundle, digest, nil
}

// CheckVerifiedBundleTarget checks an explicitly declared customer target;
// legacy bundles without a target are rejected for this customer-facing check.
func CheckVerifiedBundleTarget(bundlePath string, host runtimeconfig.Host) (BundleManifest, error) {
	bundle, _, err := CheckVerifiedBundleTargetIdentity(bundlePath, host)
	return bundle, err
}

// CheckVerifiedBundleTargetIdentity binds target validation to the verified snapshot digest.
func CheckVerifiedBundleTargetIdentity(bundlePath string, host runtimeconfig.Host) (BundleManifest, string, error) {
	return CheckVerifiedBundleTargetIdentityWithPolicy(bundlePath, host, nil)
}

func CheckVerifiedBundleTargetIdentityWithPolicy(bundlePath string, host runtimeconfig.Host, protected map[string][]string) (BundleManifest, string, error) {
	snapshot, cleanup, err := CaptureBundleSnapshot(bundlePath)
	if err != nil {
		return BundleManifest{}, "", err
	}
	defer cleanup()
	return CheckPrivateBundleSnapshotTarget(snapshot, host, protected)
}

// CheckPrivateBundleSnapshotTarget avoids copying an already isolated snapshot.
// The caller must own the snapshot and prevent concurrent modification.
func CheckPrivateBundleSnapshotTarget(snapshot string, host runtimeconfig.Host, protected map[string][]string) (BundleManifest, string, error) {
	return CheckPrivateBundleSnapshotTargetContext(context.Background(), snapshot, host, protected)
}

func CheckPrivateBundleSnapshotTargetContext(ctx context.Context, snapshot string, host runtimeconfig.Host, protected map[string][]string) (BundleManifest, string, error) {
	bundle, digest, err := readBundleIdentityContext(ctx, snapshot, protected)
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
	return copyBundleForInspectionContext(context.Background(), sourcePath, destinationPath)
}

func copyBundleForInspectionContext(ctx context.Context, sourcePath, destinationPath string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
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
	if !opened.Mode().IsRegular() || !os.SameFile(info, opened) || opened.Size() != info.Size() || opened.Size() > maxBundleInputBytes {
		return fmt.Errorf("bundle changed during open")
	}
	if err := runtimeconfig.CheckCopySpace(filepath.Dir(destinationPath), uint64(opened.Size())); err != nil {
		return err
	}
	output, err := os.OpenFile(destinationPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	reader := contextBundleReader{ctx: ctx, reader: source}
	_, copyErr := io.CopyN(output, reader, opened.Size())
	var extra [1]byte
	n, extraErr := reader.Read(extra[:])
	after, statErr := source.Stat()
	syncErr := output.Sync()
	closeErr := output.Close()
	if copyErr != nil {
		return copyErr
	}
	if statErr != nil {
		return statErr
	}
	if n != 0 || extraErr != io.EOF || after.Size() != opened.Size() || !after.ModTime().Equal(opened.ModTime()) {
		return fmt.Errorf("bundle changed during copy")
	}
	if syncErr != nil {
		return syncErr
	}
	return closeErr
}

// HashBundleSnapshot hashes compressed bytes only. No gzip or TAR parser is
// invoked. The caller owns an isolated snapshot and its lifetime.
func HashBundleSnapshot(ctx context.Context, snapshot string) (string, error) {
	if ctx == nil {
		return "", fmt.Errorf("context required")
	}
	info, err := os.Lstat(snapshot)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() || info.Size() < 1 || info.Size() > 64<<30 {
		return "", fmt.Errorf("invalid bounded bundle snapshot")
	}
	f, err := os.Open(snapshot)
	if err != nil {
		return "", err
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil {
		return "", err
	}
	if !os.SameFile(info, opened) || !opened.Mode().IsRegular() || opened.Size() != info.Size() {
		return "", fmt.Errorf("bundle snapshot changed")
	}
	hash := sha256.New()
	reader := contextBundleReader{ctx: ctx, reader: f}
	if _, err := io.CopyN(hash, reader, opened.Size()); err != nil {
		return "", err
	}
	var extra [1]byte
	if n, err := reader.Read(extra[:]); n != 0 || err != io.EOF {
		return "", fmt.Errorf("bundle snapshot changed or cancelled")
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

type contextBundleReader struct {
	ctx    context.Context
	reader io.Reader
}

func (r contextBundleReader) Read(data []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.reader.Read(data)
}

// ReadPrivateBundleSnapshotIdentityContext inspects an already isolated snapshot
// without making another potentially large private copy.
func ReadPrivateBundleSnapshotIdentityContext(ctx context.Context, snapshot string) (BundleManifest, string, error) {
	return readBundleIdentityContext(ctx, snapshot, nil)
}
