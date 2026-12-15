package runtimeconfig

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestCustomerBootstrapAcrossFamilies(t *testing.T) {
	for _, family := range []string{"debian", "rhel", "suse", "alpine", "arch"} {
		for _, arch := range []string{"amd64", "arm64"} {
			d := CustomerDiscovery{
				Host:           Host{OS: "linux", Arch: arch, Distro: family, Family: family},
				ComponentRoots: map[string]string{"baadbaan": "/opt/baadbaan"},
				VersionHints:   map[string][]string{"baadbaan": {"/opt/baadbaan/version.txt"}},
			}
			cfg, err := BootstrapCustomerConfig(d)
			if err != nil {
				t.Fatal(err)
			}
			if cfg.Target != (Target{OS: "linux", Arch: arch, Distro: family, Family: family}) || cfg.StagingExecution ||
				cfg.AllowUnsignedLab || cfg.RequireDeploymentChecks ||
				cfg.VersionFiles["baadbaan"] != "/opt/baadbaan/version.txt" ||
				cfg.InstallationRoots["baadbaan"] != "/opt/baadbaan" || len(cfg.Commands) != 0 {
				t.Fatalf("unsafe or distro-specific bootstrap: %#v", cfg)
			}
			d.ComponentRoots["baadbaan"] = "/changed"
			if cfg.InstallationRoots["baadbaan"] != "/opt/baadbaan" {
				t.Fatal("bootstrap retained mutable discovery map")
			}
		}
	}
	if _, err := BootstrapCustomerConfig(CustomerDiscovery{Host: Host{OS: "windows", Arch: "amd64"}}); err == nil {
		t.Fatal("non-Linux bootstrap accepted")
	}
}

func TestDiscoverCustomerCapabilitiesAndAdapters(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux filesystem fixture")
	}
	root := t.TempDir()
	for _, rel := range []string{
		"baadbaan_new/storage/app", "services/technical-risk-micro-service/storage/app",
		"services/update-toolbox", "services/asset-discovery", "backups",
	} {
		if err := os.MkdirAll(filepath.Join(root, filepath.FromSlash(rel)), 0700); err != nil {
			t.Fatal(err)
		}
	}
	for _, rel := range []string{
		"version.txt", "baadbaan_new/version.txt", "services/technical-risk-micro-service/version.txt",
		"services/update-toolbox/version.txt", "services/asset-discovery/version.txt",
	} {
		if err := os.WriteFile(filepath.Join(root, filepath.FromSlash(rel)), []byte("not-read\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "docker-compose.yaml"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	lookup := func(name string) (string, error) { return "/usr/bin/" + name, nil }
	probe := func(_ context.Context, executable string, args ...string) (string, error) {
		joined := executable + " " + strings.Join(args, " ")
		switch {
		case strings.Contains(joined, "docker version"):
			return "29.0.0\n", nil
		case strings.Contains(joined, "compose version"):
			return "2.40.0\n", nil
		case strings.Contains(joined, "config --services"):
			return "baadbaan_php\nbaadbaan_db\ntechnical_risk_php\ntechnical_risk_db\nasset-discovery\n", nil
		case strings.Contains(joined, "ps --services"):
			return "baadbaan_php\nbaadbaan_db\ntechnical_risk_php\ntechnical_risk_db\nasset-discovery\n", nil
		case strings.Contains(joined, "git --version"):
			return "git version 2.50.0\n", nil
		case strings.Contains(joined, "supervisorctl status"):
			return "update-toolbox RUNNING pid 42\n", nil
		case strings.Contains(joined, "systemctl is-active"):
			return "active\n", nil
		default:
			return "", os.ErrNotExist
		}
	}
	d, err := discoverCustomerWithProbe(root, Host{OS: "linux", Arch: "amd64", Distro: "ubuntu", Family: "debian"}, lookup, probe)
	if err != nil {
		t.Fatal(err)
	}
	if !d.Ready || len(d.Unresolved) != 0 || len(d.SelectedAdapters) != 5 {
		t.Fatalf("capability-backed discovery not ready: %#v", d)
	}
	if d.SelectedAdapters["toolbox"].Kind != "supervisor" || d.SelectedAdapters["baadbaan"].Kind != "docker-compose" || d.Disk.AvailableBytes == 0 {
		t.Fatalf("adapter or capacity discovery failed: %#v", d)
	}
}

func TestDiscoveryOutputIsBoundedAndSanitized(t *testing.T) {
	var output boundedDiscoveryOutput
	payload := strings.Repeat("x", discoveryOutputLimit+100)
	if n, err := output.Write([]byte(payload)); err != nil || n != len(payload) || output.Len() != discoveryOutputLimit {
		t.Fatalf("bounded output: n=%d len=%d err=%v", n, output.Len(), err)
	}
	if got := safeDiscoveryValue(" v1\nsecret\t"); got != "v1secret" {
		t.Fatalf("unsafe capability value %q", got)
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
