package patch

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/atenamir/update-toolbox-v2/internal/runtimeconfig"
)

func TestTargetedMultiComponentBundleRoundTrip(t *testing.T) {
	repoPath := createBundleTestRepo(t)
	releases := []Manifest{
		{Version: "1.0.0", PackageVersion: PackageVersion{Baadbaan: "v1", Technical: "x", Docker: "x", Toolbox: "x", Discovery: "x"}},
		{Version: "1.1.0", PackageVersion: PackageVersion{Baadbaan: "v2", Technical: "x", Docker: "x", Toolbox: "x", Discovery: "x"}},
	}
	target := runtimeconfig.Target{OS: "linux", Arch: "amd64", Family: "debian", Distro: "ubuntu"}
	bundle := filepath.Join(t.TempDir(), "targeted-bundle.tar.gz")
	if err := BuildMultiComponentPackageForTarget(releases, map[string]string{"baadbaan": repoPath}, bundle, &target); err != nil {
		t.Fatalf("build targeted bundle: %v", err)
	}
	if err := VerifyMultiComponentPackage(bundle); err != nil {
		t.Fatalf("verify bundle: %v", err)
	}
	if _, err := CheckVerifiedBundleTarget(bundle, runtimeconfig.Host{OS: "linux", Arch: "amd64", Family: "debian", Distro: "ubuntu"}); err != nil {
		t.Fatalf("matching host rejected: %v", err)
	}
	if _, err := CheckVerifiedBundleTarget(bundle, runtimeconfig.Host{OS: "linux", Arch: "amd64", Family: "rhel", Distro: "rocky"}); err == nil {
		t.Fatal("expected target mismatch for RHEL host")
	}
	if _, err := CheckVerifiedBundleTarget(bundle, runtimeconfig.Host{OS: "linux", Arch: "arm64", Family: "debian", Distro: "ubuntu"}); err == nil {
		t.Fatal("expected target mismatch for arm64 host")
	}

	dest := filepath.Join(t.TempDir(), "extracted")
	manifest, err := ExtractVerifiedMultiComponentPackage(bundle, dest)
	if err != nil {
		t.Fatalf("extract bundle: %v", err)
	}
	if manifest.Target == nil || *manifest.Target != target {
		t.Fatalf("unexpected bundle target: %#v", manifest.Target)
	}
	inner, err := ReadVerifiedPatchManifest(filepath.Join(dest, "components", "baadbaan.tar.gz"))
	if err != nil {
		t.Fatal(err)
	}
	if !bundleAndComponentTargetEqual(manifest.Target, inner.Target) {
		t.Fatalf("component target differs from bundle: %#v %#v", manifest.Target, inner.Target)
	}
	if _, err := os.Stat(filepath.Join(dest, "bundle-manifest.json")); err != nil {
		t.Fatal(err)
	}
}

func TestRejectBackwardsComponentTags(t *testing.T) {
	repoPath := createBundleTestRepo(t)
	// Platform version increases, but component Git tags point backwards.
	releases := []Manifest{
		{Version: "1.0.0", PackageVersion: PackageVersion{Baadbaan: "v2", Technical: "x", Docker: "x", Toolbox: "x", Discovery: "x"}},
		{Version: "1.1.0", PackageVersion: PackageVersion{Baadbaan: "v1", Technical: "x", Docker: "x", Toolbox: "x", Discovery: "x"}},
	}
	if _, err := BuildComponentRepositoryPlan(releases, map[string]string{"baadbaan": repoPath}); err == nil {
		t.Fatal("expected component commit ancestry downgrade rejection")
	}
}
