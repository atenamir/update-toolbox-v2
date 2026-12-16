package patch

import (
	"archive/tar"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/atenamir/update-toolbox-v2/internal/runtimeconfig"
)

const (
	maxBundleMetadataSize int64 = 1 << 20
	maxBundleContentSize  int64 = 32 << 30
)

// ExtractVerifiedMultiComponentPackage validates a V2 bundle
// and publishes its component archives in a new directory.
// It does not apply updates or extract the component archives.
func ExtractVerifiedMultiComponentPackage(
	bundlePath, destinationDir string,
) (BundleManifest, error) {
	return ExtractVerifiedMultiComponentPackageWithPolicy(bundlePath, destinationDir, nil)
}

func ExtractVerifiedMultiComponentPackageWithPolicy(bundlePath, destinationDir string, protected map[string][]string) (BundleManifest, error) {
	return ExtractVerifiedMultiComponentPackageContext(context.Background(), bundlePath, destinationDir, protected)
}

func ExtractVerifiedMultiComponentPackageContext(ctx context.Context, bundlePath, destinationDir string, protected map[string][]string) (BundleManifest, error) {
	var empty BundleManifest
	if ctx == nil {
		return empty, errors.New("context required")
	}
	if err := ctx.Err(); err != nil {
		return empty, err
	}

	if strings.TrimSpace(bundlePath) == "" ||
		strings.TrimSpace(destinationDir) == "" {
		return empty, fmt.Errorf(
			"bundle and destination paths are required",
		)
	}

	//================== Do not intentionally replace an existing destination ======================
	_, err := os.Lstat(destinationDir)
	if err == nil {
		return empty, fmt.Errorf(
			"destination already exists: %q",
			destinationDir,
		)
	}
	if !errors.Is(err, os.ErrNotExist) {
		return empty, fmt.Errorf("inspect destination: %w", err)
	}

	parent := filepath.Dir(destinationDir)
	if err := os.MkdirAll(parent, 0755); err != nil {
		return empty, fmt.Errorf("create parent: %w", err)
	}

	stage, err := os.MkdirTemp(parent, ".bundle-extract-*")
	if err != nil {
		return empty, fmt.Errorf("create staging directory: %w", err)
	}

	defer os.RemoveAll(stage)

	stream, err := openBoundedArchiveContext(ctx, bundlePath, maxBundleContentSize+maxTarOverheadBytes)
	if err != nil {
		return empty, err
	}
	defer stream.Close()
	tr := stream.tar

	packageData, err := readBundleMetadata(
		tr, "package.json",
	)
	if err != nil {
		return empty, err
	}

	var releases []Manifest
	if err := json.Unmarshal(packageData, &releases); err != nil {
		return empty, fmt.Errorf("decode package.json: %w", err)
	}

	from, to, err := SelectReleasePair(releases)
	if err != nil {
		return empty, fmt.Errorf("validate releases: %w", err)
	}

	manifestData, err := readBundleMetadata(
		tr, "bundle-manifest.json",
	)
	if err != nil {
		return empty, err
	}

	var manifest BundleManifest
	if err := json.Unmarshal(manifestData, &manifest); err != nil {
		return empty, fmt.Errorf("decode bundle manifest: %w", err)
	}

	if manifest.Format != bundleFormat ||
		manifest.FromVersion != from.Version ||
		manifest.ToVersion != to.Version {
		return empty, fmt.Errorf("bundle identity mismatch")
	}

	if manifest.Target != nil {
		if err := manifest.Target.Validate(); err != nil {
			return empty, fmt.Errorf("invalid bundle target: %w", err)
		}
	}

	changes, err := GetChangedComponents(releases)
	if err != nil {
		return empty, fmt.Errorf("detect component changes: %w", err)
	}

	if len(changes) == 0 ||
		len(changes) != len(manifest.Components) {
		return empty, fmt.Errorf("bundle component list mismatch")
	}
	selfUpdateSize, err := validateBundleSelfUpdateMetadata(manifest.SelfUpdate, manifest.Components)
	if err != nil {
		return empty, err
	}

	var totalSize int64
	for i, component := range manifest.Components {
		expected := changes[i]

		if !validBundleComponentName(component.Name) ||
			component.Name != expected.Name ||
			component.FromVersion != expected.FromVersion ||
			component.ToVersion != expected.ToVersion ||
			component.Archive != "components/"+component.Name+".tar.gz" {
			return empty, fmt.Errorf(
				"invalid component metadata: %q",
				component.Name,
			)
		}

		if component.Size < 0 ||
			component.Size > maxBundleContentSize-totalSize {
			return empty, fmt.Errorf(
				"component size limit exceeded: %q",
				component.Name,
			)
		}
		totalSize += component.Size

		hashBytes, err := hex.DecodeString(component.SHA256)
		if err != nil || len(hashBytes) != sha256.Size {
			return empty, fmt.Errorf(
				"invalid component SHA256: %q",
				component.Name,
			)
		}

		if component.SHA256 != hex.EncodeToString(hashBytes) {
			return empty, fmt.Errorf(
				"noncanonical SHA256 for %q",
				component.Name,
			)
		}
	}
	if selfUpdateSize > maxBundleContentSize-totalSize {
		return empty, fmt.Errorf("self-update artifacts exceed bundle size limit")
	}
	totalSize += selfUpdateSize

	if err := runtimeconfig.CheckCopySpace(stage, uint64(totalSize)+uint64(len(packageData))+uint64(len(manifestData))); err != nil {
		return empty, err
	}

	//================== Metadata is written only into our private staging area ======================
	if err := os.WriteFile(
		filepath.Join(stage, "package.json"),
		packageData,
		0600,
	); err != nil {
		return empty, err
	}

	if err := os.WriteFile(
		filepath.Join(stage, "bundle-manifest.json"),
		manifestData,
		0600,
	); err != nil {
		return empty, err
	}

	componentDir := filepath.Join(stage, "components")
	if err := os.Mkdir(componentDir, 0700); err != nil {
		return empty, err
	}

	for _, component := range manifest.Components {
		hdr, err := tr.Next()
		if err != nil {
			return empty, fmt.Errorf(
				"read component %q: %w",
				component.Name, err,
			)
		}

		if hdr.Name != component.Archive ||
			hdr.Typeflag != tar.TypeReg ||
			hdr.Size != component.Size {
			return empty, fmt.Errorf(
				"unexpected bundle entry %q",
				hdr.Name,
			)
		}

		//================= The file name comes from a strict allowlist,
		// never directly from an untrusted TAR path ============================
		archivePath := filepath.Join(
			componentDir,
			component.Name+".tar.gz",
		)

		out, err := os.OpenFile(
			archivePath,
			os.O_WRONLY|os.O_CREATE|os.O_EXCL,
			0600,
		)
		if err != nil {
			return empty, err
		}

		hasher := sha256.New()
		_, copyErr := io.CopyN(
			io.MultiWriter(out, hasher),
			tr,
			component.Size,
		)

		if copyErr == nil {
			copyErr = out.Sync()
		}
		closeErr := out.Close()

		if copyErr != nil {
			return empty, fmt.Errorf(
				"extract %q: %w",
				component.Name, copyErr,
			)
		}
		if closeErr != nil {
			return empty, closeErr
		}

		if hex.EncodeToString(hasher.Sum(nil)) != component.SHA256 {
			return empty, fmt.Errorf(
				"SHA256 mismatch for %q",
				component.Name,
			)
		}

		//================== Verify the nested archive, not only its outer hash =======================
		inner, err := ReadVerifiedPatchManifestContext(ctx, archivePath)
		if err != nil {
			return empty, fmt.Errorf(
				"read component manifest %q: %w",
				component.Name, err,
			)
		}

		if err := validateNestedPatchIdentity(manifest.Target, component, inner, protected[component.Name]); err != nil {
			return empty, err
		}
	}
	if err := extractBundleSelfUpdateEntries(tr, stage, manifest.SelfUpdate); err != nil {
		return empty, err
	}

	//================ Reject any extra TAR entries ======================
	if _, err := tr.Next(); err != io.EOF {
		if err == nil {
			return empty, fmt.Errorf("unexpected extra bundle entry")
		}
		return empty, fmt.Errorf("read bundle trailer: %w", err)
	}

	// Consume gzip to detect checksum/trailer errors.
	if err := stream.finish(); err != nil {
		return empty, fmt.Errorf("invalid gzip stream: %w", err)
	}

	//============ Publish the complete validated directory=======================
	//=============== This assumes a single publisher for destinationDir =========================
	if _, err := os.Lstat(destinationDir); err == nil {
		return empty, fmt.Errorf("destination was created concurrently")
	} else if !errors.Is(err, os.ErrNotExist) {
		return empty, err
	}

	if err := ctx.Err(); err != nil {
		return empty, err
	}
	if err := os.Rename(stage, destinationDir); err != nil {
		return empty, fmt.Errorf(
			"publish extracted package: %w",
			err,
		)
	}

	return manifest, nil
}

func readBundleMetadata(
	tr *tar.Reader,
	expected string,
) ([]byte, error) {
	hdr, err := tr.Next()
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", expected, err)
	}

	if hdr.Name != expected ||
		hdr.Typeflag != tar.TypeReg ||
		hdr.Size < 0 ||
		hdr.Size > maxBundleMetadataSize {
		return nil, fmt.Errorf(
			"invalid metadata entry %q, expected %q",
			hdr.Name, expected,
		)
	}

	data, err := io.ReadAll(
		io.LimitReader(tr, hdr.Size),
	)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", expected, err)
	}

	if int64(len(data)) != hdr.Size {
		return nil, fmt.Errorf("truncated metadata: %s", expected)
	}

	return data, nil
}
