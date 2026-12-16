package patch

import (
	"archive/tar"
	"compress/gzip"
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

const bundleFormat = "toolbox-v2-bundle-v1"

type BundleComponent struct {
	Name        string `json:"name"`
	FromVersion string `json:"from_version"`
	ToVersion   string `json:"to_version"`
	Archive     string `json:"archive"`
	SHA256      string `json:"sha256"`
	Size        int64  `json:"size"`
}

type BundleManifest struct {
	Format      string                `json:"format"`
	FromVersion string                `json:"from_version"`
	ToVersion   string                `json:"to_version"`
	Components  []BundleComponent     `json:"components"`
	Target      *runtimeconfig.Target `json:"target,omitempty"`
	SelfUpdate  *BundleSelfUpdate     `json:"self_update,omitempty"`
}

// BuildMultiComponentPackage creates a verified bundle of component patch archives.
// It does not install updates and does not overwrite existing output.
func BuildMultiComponentPackage(releases []Manifest, repos map[string]string, outputPath string) error {
	return BuildMultiComponentPackageForTarget(releases, repos, outputPath, nil)
}

// BuildMultiComponentPackageForTarget stamps a platform target on the bundle
// and each nested component patch. Nil is permitted for legacy lab fixtures only.
func BuildMultiComponentPackageForTarget(releases []Manifest, repos map[string]string, outputPath string, target *runtimeconfig.Target) error {
	return buildMultiComponentPackage(releases, repos, outputPath, target, nil)
}

func BuildMultiComponentPackageWithConfig(releases []Manifest, repos map[string]string, outputPath string, cfg runtimeconfig.Config) error {
	return BuildMultiComponentPackageWithConfigContext(context.Background(), releases, repos, outputPath, cfg)
}

func BuildMultiComponentPackageWithConfigContext(ctx context.Context, releases []Manifest, repos map[string]string, outputPath string, cfg runtimeconfig.Config) error {
	return BuildMultiComponentPackageWithVendorConfigContext(ctx, releases, repos, outputPath, cfg, nil)
}

// BuildMultiComponentPackageWithVendorConfigContext folds signed prepared
// dependency artifacts into their application component patches.
func BuildMultiComponentPackageWithVendorConfigContext(ctx context.Context, releases []Manifest, repos map[string]string, outputPath string, cfg runtimeconfig.Config, vendor map[string]VendorBuildInput) error {
	if err := cfg.Validate(); err != nil {
		return err
	}
	if len(vendor) > 0 && cfg.BundlePublicKey == "" {
		return fmt.Errorf("trusted bundle public key required for vendor artifacts")
	}
	return buildMultiComponentPackageWithVendor(ctx, releases, repos, outputPath, &cfg.Target, cfg.ProtectedPaths, vendor, cfg.BundlePublicKey, nil)
}

// BuildMultiComponentPackageWithArtifactsContext adds the independently
// signed real Go binary required when a production bundle changes Toolbox.
func BuildMultiComponentPackageWithArtifactsContext(ctx context.Context, releases []Manifest, repos map[string]string, outputPath string, cfg runtimeconfig.Config, vendor map[string]VendorBuildInput, selfUpdate *SelfUpdateBuildInput) error {
	if err := cfg.Validate(); err != nil {
		return err
	}
	if cfg.BundlePublicKey == "" {
		return fmt.Errorf("trusted bundle public key required for release artifacts")
	}
	return buildMultiComponentPackageWithVendor(ctx, releases, repos, outputPath, &cfg.Target, cfg.ProtectedPaths, vendor, cfg.BundlePublicKey, selfUpdate)
}

func buildMultiComponentPackage(releases []Manifest, repos map[string]string, outputPath string, target *runtimeconfig.Target, protected map[string][]string) error {
	return buildMultiComponentPackageContext(context.Background(), releases, repos, outputPath, target, protected)
}

func buildMultiComponentPackageContext(ctx context.Context, releases []Manifest, repos map[string]string, outputPath string, target *runtimeconfig.Target, protected map[string][]string) error {
	return buildMultiComponentPackageWithVendor(ctx, releases, repos, outputPath, target, protected, nil, "", nil)
}

func buildMultiComponentPackageWithVendor(ctx context.Context, releases []Manifest, repos map[string]string, outputPath string, target *runtimeconfig.Target, protected map[string][]string, vendor map[string]VendorBuildInput, publicKey string, selfUpdate *SelfUpdateBuildInput) error {
	if ctx == nil {
		return fmt.Errorf("context required")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if target != nil {
		if err := target.Validate(); err != nil {
			return fmt.Errorf("invalid bundle target: %w", err)
		}
	}
	if strings.TrimSpace(outputPath) == "" {
		return fmt.Errorf("output path is required")
	}
	from, to, err := SelectReleasePair(releases)
	if err != nil {
		return err
	}
	plans, err := buildComponentRepositoryPlanContext(ctx, releases, repos)
	if err != nil {
		return err
	}
	if len(plans) == 0 {
		return fmt.Errorf("no changed components")
	}

	for component := range vendor {
		found := false
		for _, plan := range plans {
			if plan.Name == component {
				found = true
				break
			}
		}
		if !found || (component != "baadbaan" && component != "technical") {
			return fmt.Errorf("unexpected vendor artifact for %q", component)
		}
	}
	stage, err := os.MkdirTemp("", "toolbox-bundle-stage-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)

	manifest := BundleManifest{
		Format:      bundleFormat,
		FromVersion: from.Version,
		ToVersion:   to.Version,
		Components:  make([]BundleComponent, 0, len(plans)),
		Target:      target,
	}
	for _, plan := range plans {
		if !validBundleComponentName(plan.Name) {
			return fmt.Errorf("invalid component %q", plan.Name)
		}
		artifact := filepath.Join(stage, plan.Name+".tar.gz")
		var input *VendorBuildInput
		if value, ok := vendor[plan.Name]; ok {
			input = &value
		}
		if _, err := buildComponentArchiveWithComposer(ctx, plan, artifact, target, protected[plan.Name], input, publicKey); err != nil {
			return fmt.Errorf("build %s: %w", plan.Name, err)
		}
		f, err := os.Open(artifact)
		if err != nil {
			return err
		}
		hasher := sha256.New()
		size, copyErr := io.Copy(hasher, contextBundleReader{ctx: ctx, reader: f})
		closeErr := f.Close()
		if copyErr != nil {
			return copyErr
		}
		if closeErr != nil {
			return closeErr
		}
		manifest.Components = append(manifest.Components, BundleComponent{
			Name:        plan.Name,
			FromVersion: plan.FromTag,
			ToVersion:   plan.ToTag,
			Archive:     "components/" + plan.Name + ".tar.gz",
			SHA256:      hex.EncodeToString(hasher.Sum(nil)),
			Size:        size,
		})
	}
	if selfUpdate != nil {
		var toolbox BundleComponent
		for _, component := range manifest.Components {
			if component.Name == "toolbox" {
				toolbox = component
				break
			}
		}
		if toolbox.Name == "" {
			return errors.New("self-update artifacts supplied without a changed Toolbox component")
		}
		manifest.SelfUpdate, err = prepareBundleSelfUpdate(ctx, stage, toolbox, target, publicKey, selfUpdate)
		if err != nil {
			return err
		}
	}
	packageJSON, err := json.MarshalIndent(releases, "", "  ")
	if err != nil {
		return err
	}
	bundleJSON, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return err
	}

	dir := filepath.Dir(outputPath)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".toolbox-bundle-*.tar.gz")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)
	if err := writeBundleContext(ctx, tmp, packageJSON, bundleJSON, manifest, stage); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := VerifyMultiComponentPackageWithPolicy(tmpPath, protected); err != nil {
		return fmt.Errorf("verify bundle: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := os.Link(tmpPath, outputPath); err != nil {
		return fmt.Errorf("publish bundle: %w", err)
	}
	return nil
}

func validBundleComponentName(name string) bool {
	switch name {
	case "baadbaan", "technical", "docker", "toolbox", "discovery":
		return true
	}
	return false
}

func writeBundle(out *os.File, packageJSON, bundleJSON []byte, manifest BundleManifest, stage string) error {
	return writeBundleContext(context.Background(), out, packageJSON, bundleJSON, manifest, stage)
}

func writeBundleContext(ctx context.Context, out *os.File, packageJSON, bundleJSON []byte, manifest BundleManifest, stage string) error {
	gz := gzip.NewWriter(out)
	tw := tar.NewWriter(gz)
	writeBytes := func(name string, data []byte) error {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0644, Size: int64(len(data)), Typeflag: tar.TypeReg}); err != nil {
			return err
		}
		_, err := tw.Write(data)
		return err
	}
	if err := writeBytes("package.json", packageJSON); err != nil {
		return err
	}
	if err := writeBytes("bundle-manifest.json", bundleJSON); err != nil {
		return err
	}

	for _, entry := range manifest.Components {
		file, err := os.Open(filepath.Join(stage, entry.Name+".tar.gz"))
		if err != nil {
			return err
		}
		if err := tw.WriteHeader(&tar.Header{Name: entry.Archive, Mode: 0644, Size: entry.Size, Typeflag: tar.TypeReg}); err != nil {
			_ = file.Close()
			return err
		}
		hasher := sha256.New()
		size, copyErr := io.CopyN(io.MultiWriter(tw, hasher), contextBundleReader{ctx: ctx, reader: file}, entry.Size)
		var extra [1]byte
		var extraCount int
		var readErr error
		if copyErr == nil {
			extraCount, readErr = file.Read(extra[:])
		}
		closeErr := file.Close()
		if copyErr != nil {
			return copyErr
		}
		if size != entry.Size || extraCount != 0 || readErr != io.EOF {
			return fmt.Errorf("component %s changed while bundling", entry.Name)
		}
		if closeErr != nil {
			return closeErr
		}
		if hex.EncodeToString(hasher.Sum(nil)) != entry.SHA256 {
			return fmt.Errorf("component %s hash changed", entry.Name)
		}
	}
	if err := writeBundleSelfUpdate(ctx, tw, stage, manifest.SelfUpdate); err != nil {
		return err
	}
	if err := tw.Close(); err != nil {
		return err
	}
	return gz.Close()
}

// VerifyMultiComponentPackage validates the outer bundle and every embedded patch,
// including hashes, version metadata, file manifests, and OS targets.
func VerifyMultiComponentPackage(path string) error {
	return VerifyMultiComponentPackageWithPolicy(path, nil)
}

func VerifyMultiComponentPackageWithPolicy(path string, protected map[string][]string) error {
	return VerifyMultiComponentPackageContext(context.Background(), path, protected)
}

func VerifyMultiComponentPackageContext(ctx context.Context, path string, protected map[string][]string) error {
	stream, err := openBoundedArchiveContext(ctx, path, maxBundleContentSize+maxTarOverheadBytes)
	if err != nil {
		return err
	}
	defer stream.Close()
	tr := stream.tar
	readJSON := func(expected string, max int64) ([]byte, error) {
		hdr, err := tr.Next()
		if err != nil {
			return nil, err
		}
		if hdr.Name != expected || hdr.Typeflag != tar.TypeReg || hdr.Size < 0 || hdr.Size > max {
			return nil, fmt.Errorf("unexpected bundle entry %q", hdr.Name)
		}
		data, err := io.ReadAll(io.LimitReader(tr, hdr.Size))
		if err != nil {
			return nil, err
		}
		if int64(len(data)) != hdr.Size {
			return nil, fmt.Errorf("truncated metadata %q", expected)
		}
		return data, nil
	}
	pkgData, err := readJSON("package.json", 1<<20)
	if err != nil {
		return err
	}
	var releases []Manifest
	if err := json.Unmarshal(pkgData, &releases); err != nil {
		return err
	}
	from, to, err := SelectReleasePair(releases)
	if err != nil {
		return err
	}
	manifestData, err := readJSON("bundle-manifest.json", 1<<20)
	if err != nil {
		return err
	}
	var manifest BundleManifest
	if err := json.Unmarshal(manifestData, &manifest); err != nil {
		return err
	}
	if manifest.Format != bundleFormat || manifest.FromVersion != from.Version || manifest.ToVersion != to.Version {
		return fmt.Errorf("invalid bundle identity")
	}
	if manifest.Target != nil {
		if err := manifest.Target.Validate(); err != nil {
			return fmt.Errorf("invalid bundle target: %w", err)
		}
	}
	changes, err := GetChangedComponents(releases)
	if err != nil {
		return err
	}
	if len(changes) == 0 || len(changes) != len(manifest.Components) {
		return fmt.Errorf("component list mismatch")
	}
	selfUpdateSize, err := validateBundleSelfUpdateMetadata(manifest.SelfUpdate, manifest.Components)
	if err != nil {
		return err
	}
	var totalSize int64
	for i, component := range manifest.Components {
		wanted := changes[i]
		if !validBundleComponentName(component.Name) || component.Name != wanted.Name || component.FromVersion != wanted.FromVersion || component.ToVersion != wanted.ToVersion || component.Archive != "components/"+component.Name+".tar.gz" || component.Size < 0 || component.Size > maxBundleContentSize-totalSize || len(component.SHA256) != 64 {
			return fmt.Errorf("invalid component manifest for %q", component.Name)
		}
		totalSize += component.Size
		if _, err := hex.DecodeString(component.SHA256); err != nil {
			return err
		}
		hdr, err := tr.Next()
		if err != nil {
			return err
		}
		if hdr.Name != component.Archive || hdr.Typeflag != tar.TypeReg || hdr.Size != component.Size {
			return fmt.Errorf("unexpected component entry %q", hdr.Name)
		}
		// Copy the exact embedded bytes into a private file. The nested patch
		// verifier must examine these bytes, not a separately supplied path.
		// Size is capped by the bundle metadata checks above.
		tmp, err := os.CreateTemp("", "toolbox-verify-component-*.tar.gz")
		if err != nil {
			return fmt.Errorf("stage component %q for verification: %w", component.Name, err)
		}
		tmpPath := tmp.Name()
		verifyErr := func() error {
			defer os.Remove(tmpPath)
			hasher := sha256.New()
			if _, err := io.CopyN(io.MultiWriter(tmp, hasher), tr, component.Size); err != nil {
				_ = tmp.Close()
				return fmt.Errorf("read component %q: %w", component.Name, err)
			}
			if err := tmp.Close(); err != nil {
				return fmt.Errorf("close staged component %q: %w", component.Name, err)
			}
			if hex.EncodeToString(hasher.Sum(nil)) != component.SHA256 {
				return fmt.Errorf("component hash mismatch for %q", component.Name)
			}
			inner, err := ReadVerifiedPatchManifestContext(ctx, tmpPath)
			if err != nil {
				return fmt.Errorf("invalid nested patch for %q: %w", component.Name, err)
			}
			return validateNestedPatchIdentity(manifest.Target, component, inner, protected[component.Name])
		}()
		if verifyErr != nil {
			return verifyErr
		}
	}
	if selfUpdateSize > maxBundleContentSize-totalSize {
		return fmt.Errorf("self-update artifacts exceed bundle size limit")
	}
	if err := verifyBundleSelfUpdateEntries(tr, manifest.SelfUpdate); err != nil {
		return err
	}
	if _, err := tr.Next(); err != io.EOF {
		if err == nil {
			return fmt.Errorf("unexpected extra bundle entry")
		}
		return err
	}
	if err := stream.finish(); err != nil {
		return fmt.Errorf("invalid gzip trailer: %w", err)
	}
	return nil
}

func validateNestedPatchIdentity(target *runtimeconfig.Target, component BundleComponent, inner PatchManifest, protected []string) error {
	if err := ValidateProtectedManifest(inner, protected); err != nil {
		return fmt.Errorf("component %q: %w", component.Name, err)
	}
	if inner.FromVersion != component.FromVersion || inner.ToVersion != component.ToVersion {
		return fmt.Errorf("nested patch version mismatch for %q", component.Name)
	}
	if !bundleAndComponentTargetEqual(target, inner.Target) {
		return fmt.Errorf("nested patch target mismatch for %q", component.Name)
	}
	if inner.Composer != nil {
		if component.Name != "baadbaan" && component.Name != "technical" {
			return fmt.Errorf("unexpected Composer transition for component %q", component.Name)
		}
		if configuredProtectedPath("composer.json", protected) || configuredProtectedPath("composer.lock", protected) || configuredProtectedPath("vendor", protected) {
			return fmt.Errorf("Composer transition intersects protected deployment paths")
		}
	}
	return nil
}
