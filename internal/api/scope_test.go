package api

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/atenamir/update-toolbox-v2/internal/application"
	"github.com/atenamir/update-toolbox-v2/internal/runtimeconfig"
)

func TestPreflightScopePinsBundleAndVersionFiles(t *testing.T) {
	root := t.TempDir()
	bundle := filepath.Join(root, "release.tar.gz")
	if err := os.WriteFile(bundle, []byte("lab artifact"), 0600); err != nil {
		t.Fatal(err)
	}
	version := filepath.Join(t.TempDir(), "version.txt")
	if err := os.WriteFile(version, []byte("v1.0.0"), 0600); err != nil {
		t.Fatal(err)
	}
	c := runtimeconfig.Default()
	c.BundleRoot = root
	c.VersionFiles = map[string]string{"baadbaan": version}
	request := application.PreflightRequest{
		BundlePath: bundle, VersionFiles: map[string]string{"baadbaan": version},
	}
	if err := enforcePreflightScope(&c, request); err != nil {
		t.Fatalf("expected approved paths: %v", err)
	}
	other := filepath.Join(t.TempDir(), "release.tar.gz")
	if err := os.WriteFile(other, []byte("outside"), 0600); err != nil {
		t.Fatal(err)
	}
	request.BundlePath = other
	if err := enforcePreflightScope(&c, request); err == nil {
		t.Fatal("outside bundle accepted")
	}
	request.BundlePath = bundle
	request.VersionFiles["baadbaan"] = other
	if err := enforcePreflightScope(&c, request); err == nil {
		t.Fatal("unapproved version file accepted")
	}
}

func TestPreflightScopeRequiresApprovedInventory(t *testing.T) {
	cfg := runtimeconfig.Default()
	if err := enforcePreflightScope(&cfg, application.PreflightRequest{}); err == nil {
		t.Fatal("missing API inventory allowed")
	}
}

func TestScopedSnapshotDoesNotReopenRequestPaths(t *testing.T) {
	root := t.TempDir()
	bundle := filepath.Join(root, "bundle.tar.gz")
	version := filepath.Join(root, "version.txt")
	for path, data := range map[string]string{bundle: "original bundle", version: "1.0.0"} {
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	cfg := runtimeconfig.Default()
	cfg.BundleRoot = root
	cfg.VersionFiles = map[string]string{"baadbaan": version}
	req := application.PreflightRequest{BundlePath: bundle, VersionFiles: cfg.VersionFiles}
	snapshot, cleanup, err := snapshotPreflightScope(&cfg, req)
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	if err := os.WriteFile(bundle, []byte("replaced bundle"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(version, []byte("2.0.0"), 0600); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]string{snapshot.BundlePath: "original bundle", snapshot.VersionFiles["baadbaan"]: "1.0.0"} {
		got, err := os.ReadFile(path)
		if err != nil || string(got) != want {
			t.Fatalf("snapshot changed: %q, %v", got, err)
		}
	}
}
