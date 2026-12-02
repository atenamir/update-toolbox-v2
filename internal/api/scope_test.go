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
