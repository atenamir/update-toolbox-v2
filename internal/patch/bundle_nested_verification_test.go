package patch

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/atenamir/update-toolbox-v2/internal/runtimeconfig"
)

// Build a bundle whose external metadata/hash are consistent with an
// intentionally invalid inner patch. The verifier must reject it.
func makeNestedVerificationFixture(t *testing.T, inner []byte, innerTarget *runtimeconfig.Target, from, to string) string {
	t.Helper()
	stage := t.TempDir()
	if err := os.WriteFile(filepath.Join(stage, "baadbaan.tar.gz"), inner, 0600); err != nil {
		t.Fatal(err)
	}
	releaseHistory := []Manifest{
		{Version: "1.0", PackageVersion: PackageVersion{Baadbaan: "v1", Technical: "x", Docker: "x", Toolbox: "x", Discovery: "x"}},
		{Version: "1.1", PackageVersion: PackageVersion{Baadbaan: "v2", Technical: "x", Docker: "x", Toolbox: "x", Discovery: "x"}},
	}
	hash := sha256.Sum256(inner)
	bundle := BundleManifest{
		Format: bundleFormat, FromVersion: "1.0", ToVersion: "1.1",
		Target: innerTarget,
		Components: []BundleComponent{{
			Name: "baadbaan", FromVersion: from, ToVersion: to,
			Archive: "components/baadbaan.tar.gz",
			SHA256:  hex.EncodeToString(hash[:]), Size: int64(len(inner)),
		}},
	}
	releasesJSON, err := json.Marshal(releaseHistory)
	if err != nil {
		t.Fatal(err)
	}
	manifestJSON, err := json.Marshal(bundle)
	if err != nil {
		t.Fatal(err)
	}
	outputPath := filepath.Join(t.TempDir(), "bundle.tar.gz")
	out, err := os.Create(outputPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := writeBundle(out, releasesJSON, manifestJSON, bundle, stage); err != nil {
		_ = out.Close()
		t.Fatal(err)
	}
	if err := out.Close(); err != nil {
		t.Fatal(err)
	}
	return outputPath
}

func TestVerifyBundleRejectsInvalidNestedArchiveWithMatchingOuterHash(t *testing.T) {
	bundle := makeNestedVerificationFixture(t, []byte("this is not gzip"), nil, "v1", "v2")
	if err := VerifyMultiComponentPackage(bundle); err == nil || !strings.Contains(err.Error(), "invalid nested patch") {
		t.Fatalf("expected nested patch failure, got %v", err)
	}
}

func TestVerifyBundleRejectsNestedPatchVersionMismatch(t *testing.T) {
	innerPath := filepath.Join(t.TempDir(), "nested.tar.gz")
	innerManifest := PatchManifest{FromVersion: "v9", ToVersion: "v10", Files: []PatchFile{}}
	if err := CreatePatchArchive(innerManifest, "", innerPath); err != nil {
		t.Fatal(err)
	}
	inner, err := os.ReadFile(innerPath)
	if err != nil {
		t.Fatal(err)
	}
	bundle := makeNestedVerificationFixture(t, inner, nil, "v1", "v2")
	if err := VerifyMultiComponentPackage(bundle); err == nil || !strings.Contains(err.Error(), "nested patch version mismatch") {
		t.Fatalf("expected inner version mismatch, got %v", err)
	}
}

func TestVerifyBundleRejectsNestedPatchTargetMismatch(t *testing.T) {
	target := runtimeconfig.Target{OS: "linux", Arch: "amd64", Family: "debian"}
	innerPath := filepath.Join(t.TempDir(), "nested.tar.gz")
	innerManifest := PatchManifest{FromVersion: "v1", ToVersion: "v2", Files: []PatchFile{}}
	if err := CreatePatchArchive(innerManifest, "", innerPath); err != nil {
		t.Fatal(err)
	}
	inner, err := os.ReadFile(innerPath)
	if err != nil {
		t.Fatal(err)
	}
	bundle := makeNestedVerificationFixture(t, inner, &target, "v1", "v2")
	if err := VerifyMultiComponentPackage(bundle); err == nil || !strings.Contains(err.Error(), "nested patch target mismatch") {
		t.Fatalf("expected inner target mismatch, got %v", err)
	}
}
