package runtimeconfig

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestCustomerBootstrapAcrossFamilies(t *testing.T) {
	for _, family := range []string{"debian", "rhel", "suse", "alpine", "arch"} {
		for _, arch := range []string{"amd64", "arm64"} {
			d := CustomerDiscovery{Host: Host{OS: "linux", Arch: arch, Family: family}}
			cfg, err := BootstrapCustomerConfig(d)
			if err != nil {
				t.Fatal(err)
			}
			if cfg.Target != (Target{OS: "linux", Arch: arch}) || cfg.StagingExecution ||
				cfg.AllowUnsignedLab || cfg.RequireDeploymentChecks || len(cfg.VersionFiles) != 0 ||
				len(cfg.Commands) != 0 || len(cfg.InstallationRoots) != 0 {
				t.Fatalf("unsafe or distro-specific bootstrap: %#v", cfg)
			}
		}
	}
	if _, err := BootstrapCustomerConfig(CustomerDiscovery{Host: Host{OS: "windows", Arch: "amd64"}}); err == nil {
		t.Fatal("non-Linux bootstrap accepted")
	}
}

func TestDiscoverCustomerCandidates(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux filesystem fixture")
	}
	root := t.TempDir()
	for _, path := range []string{"baadbaan_new", "services/update-toolbox"} {
		if err := os.MkdirAll(filepath.Join(root, path), 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "docker-compose.yml"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "baadbaan_new", "version.txt"), []byte("unverified"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "baadbaan_new"), filepath.Join(root, "services", "asset-discovery")); err != nil {
		t.Fatal(err)
	}
	lookup := func(string) (string, error) { return "", os.ErrNotExist }
	d, err := discoverCustomer(root, Host{OS: "linux", Arch: "amd64", Family: "rhel"}, lookup)
	if err != nil {
		t.Fatal(err)
	}
	if d.Ready || len(d.Unresolved) == 0 || len(d.ComposeFiles) != 1 || len(d.VersionHints["baadbaan"]) != 1 ||
		d.ComponentRoots["discovery"] != "" || d.ComponentRoots["technical"] != "" {
		t.Fatalf("unsafe or incomplete discovery: %#v", d)
	}
	if _, err := discoverCustomer(filepath.Join(root, "services", "asset-discovery"), d.Host, lookup); err == nil {
		t.Fatal("symlink root accepted")
	}
}

func TestWriteBootstrapNeverOverwrites(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux publication fixture")
	}
	d := CustomerDiscovery{Host: Host{OS: "linux", Arch: "amd64"}}
	cfg, err := BootstrapCustomerConfig(d)
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	p := filepath.Join(root, "runtime.json")
	if err := WriteBootstrapConfig(p, cfg); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(p)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatal("configuration is not private")
	}
	if err := WriteBootstrapConfig(p, cfg); err == nil {
		t.Fatal("overwrite accepted")
	}
	after, err := os.ReadFile(p)
	if err != nil || string(before) != string(after) {
		t.Fatal("existing configuration changed")
	}
	link := filepath.Join(root, "link.json")
	if err := os.Symlink(p, link); err != nil {
		t.Fatal(err)
	}
	if err := WriteBootstrapConfig(link, cfg); err == nil {
		t.Fatal("symlink overwrite accepted")
	}
	cfg.StagingExecution = true
	if err := WriteBootstrapConfig(filepath.Join(root, "active.json"), cfg); err == nil {
		t.Fatal("execution-enabled bootstrap accepted")
	}
}
