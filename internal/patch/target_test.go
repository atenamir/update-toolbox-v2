package patch

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/atenamir/update-toolbox-v2/internal/runtimeconfig"
)

func TestTargetedPatchManifestRoundTrip(t *testing.T) {
	target := runtimeconfig.Target{OS: "linux", Arch: "amd64", Family: "debian"}
	manifest := PatchManifest{FromVersion: "v1.0.0", ToVersion: "v1.1.0", Files: []PatchFile{}, Target: &target}
	if err := ValidatePatchManifest(manifest); err != nil {
		t.Fatal(err)
	}
	archive := filepath.Join(t.TempDir(), "targeted.tar.gz")
	if err := CreatePatchArchive(manifest, "", archive); err != nil {
		t.Fatal(err)
	}
	got, err := ReadVerifiedPatchManifest(archive)
	if err != nil {
		t.Fatal(err)
	}
	if got.Target == nil || *got.Target != target {
		t.Fatalf("target changed: %#v", got.Target)
	}
}

func TestTargetedPatchRejectsWrongHostBeforeMutation(t *testing.T) {
	incompatibleOS := "linux"
	if runtime.GOOS == "linux" {
		incompatibleOS = "windows"
	}
	target := runtimeconfig.Target{OS: incompatibleOS, Arch: runtime.GOARCH}
	manifest := PatchManifest{FromVersion: "v1.0.0", ToVersion: "v1.1.0", Files: []PatchFile{}, Target: &target}
	archive := filepath.Join(t.TempDir(), "patch.tar.gz")
	if err := CreatePatchArchive(manifest, "", archive); err != nil {
		t.Fatal(err)
	}
	installation := t.TempDir()
	original := []byte("v1.0.0\n")
	if err := os.WriteFile(filepath.Join(installation, "version.txt"), original, 0600); err != nil {
		t.Fatal(err)
	}
	_, _, err := ApplyPatchToCopy(archive, installation)
	if err == nil || !strings.Contains(err.Error(), "incompatible patch target") {
		t.Fatalf("want OS mismatch error, got %v", err)
	}
	after, readErr := os.ReadFile(filepath.Join(installation, "version.txt"))
	if readErr != nil {
		t.Fatal(readErr)
	}
	if string(after) != string(original) {
		t.Fatal("original installation modified")
	}
}

func TestPatchRejectsMalformedTarget(t *testing.T) {
	target := runtimeconfig.Target{OS: "linux", Arch: "amd64", Distro: "ubuntu", Family: "rhel"}
	err := ValidatePatchManifest(PatchManifest{FromVersion: "v1.0.0", ToVersion: "v1.1.0", Target: &target})
	if err == nil {
		t.Fatal("want distro family mismatch")
	}
	if errors.Is(err, os.ErrNotExist) {
		t.Fatalf("unexpected error: %v", err)
	}
}
