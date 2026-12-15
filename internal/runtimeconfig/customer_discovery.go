package runtimeconfig

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// CustomerDiscovery reports candidates, not an authorization to mutate a host.
type CustomerDiscovery struct {
	Host           Host                `json:"host"`
	Root           string              `json:"root"`
	ComponentRoots map[string]string   `json:"component_roots"`
	ComposeFiles   []string            `json:"compose_files"`
	VersionHints   map[string][]string `json:"version_file_candidates"`
	Executables    map[string]string   `json:"executables"`
	Unresolved     []string            `json:"unresolved"`
	Ready          bool                `json:"ready_for_update"`
}

// DiscoverCustomer reads filesystem metadata and PATH only. It never runs
// executables, reads customer credentials or derives release tags from names.
func DiscoverCustomer(root string) (CustomerDiscovery, error) {
	return discoverCustomer(root, DetectHost(), exec.LookPath)
}

func discoverCustomer(root string, host Host, lookup func(string) (string, error)) (CustomerDiscovery, error) {
	d := CustomerDiscovery{
		Host: host, Root: root, ComponentRoots: map[string]string{},
		ComposeFiles: []string{}, VersionHints: map[string][]string{},
		Executables: map[string]string{}, Unresolved: []string{},
	}
	if host.OS != "linux" {
		return d, errors.New("customer discovery requires Linux")
	}
	if !filepath.IsAbs(root) || filepath.Clean(root) != root || root == "/" || strings.ContainsAny(root, "\\\x00\r\n") {
		return d, errors.New("installation root must be a clean absolute non-root path")
	}
	resolved, err := filepath.EvalSymlinks(root)
	if err != nil {
		return d, fmt.Errorf("installation root: %w", err)
	}
	if resolved != root {
		return d, errors.New("installation root contains a symbolic link; supply its canonical path")
	}
	info, err := os.Stat(root)
	if err != nil {
		return d, err
	}
	if !info.IsDir() {
		return d, errors.New("installation root is not a directory")
	}
	if host.Family == "" {
		d.Unresolved = append(d.Unresolved, "unknown Linux family; verify external dependencies")
	}
	// The relative layout is taken from the V1 installation contract.
	for _, component := range []struct{ name, rel string }{
		{"docker", "."},
		{"baadbaan", "baadbaan_new"},
		{"technical", "services/technical-risk-micro-service"},
		{"toolbox", "services/update-toolbox"},
		{"discovery", "services/asset-discovery"},
	} {
		candidate := filepath.Join(root, component.rel)
		if !plainCandidate(candidate, true) {
			d.Unresolved = append(d.Unresolved, "missing or noncanonical component root: "+component.name)
			continue
		}
		d.ComponentRoots[component.name] = candidate
		for _, name := range []string{"version.txt", "VERSION", "version", "version.json", "versions.json"} {
			p := filepath.Join(candidate, name)
			if plainCandidate(p, false) {
				d.VersionHints[component.name] = append(d.VersionHints[component.name], p)
			}
		}
	}
	for _, name := range []string{"compose.yaml", "compose.yml", "docker-compose.yaml", "docker-compose.yml"} {
		p := filepath.Join(root, name)
		if plainCandidate(p, false) {
			d.ComposeFiles = append(d.ComposeFiles, p)
		}
	}
	if len(d.ComposeFiles) != 1 {
		d.Unresolved = append(d.Unresolved, "select exactly one trusted Compose configuration")
	}
	for _, name := range []string{"docker", "git", "supervisorctl", "systemctl"} {
		p, err := lookup(name)
		if err == nil && filepath.IsAbs(p) {
			d.Executables[name] = p
		}
	}
	if d.Executables["docker"] == "" || d.Executables["git"] == "" {
		d.Unresolved = append(d.Unresolved, "Docker and Git executables must be verified")
	}
	// A candidate is not proof of installed release identity or a safe adapter.
	d.Unresolved = append(d.Unresolved,
		"verify installed release identities and version file format",
		"approve Compose project, service inventory and writer fencing",
		"configure trusted signing key and authenticated API",
		"validate product-specific adapters, backup and recovery")
	return d, nil
}

func plainCandidate(p string, directory bool) bool {
	resolved, err := filepath.EvalSymlinks(p)
	if err != nil || resolved != p {
		return false
	}
	info, err := os.Lstat(p)
	if err != nil {
		return false
	}
	if directory {
		return info.IsDir()
	}
	return info.Mode().IsRegular()
}

// BootstrapCustomerConfig creates a distro-neutral, non-executing starting
// configuration. Discovered paths are only candidates until independently
// reviewed; no trusted release identity or mutation commands are invented.
func BootstrapCustomerConfig(d CustomerDiscovery) (Config, error) {
	if d.Host.OS != "linux" {
		return Config{}, errors.New("customer bootstrap requires Linux")
	}
	cfg := Default()
	cfg.Target = Target{OS: d.Host.OS, Arch: d.Host.Arch}
	cfg.BackupDir = "/tmp"
	cfg.StateDir = "/var/lib/update-toolbox/state"
	cfg.BundleRoot = "/var/lib/update-toolbox/bundles"
	cfg.DurableBackupDir = "/var/lib/update-toolbox/backups"
	cfg.LogFile = "/var/lib/update-toolbox/state/updatetoolbox.log"
	cfg.StagingExecution = false
	return cfg, cfg.Validate()
}

// WriteBootstrapConfig publishes a private file without replacing an existing
// configuration, including a symlink. The caller creates the parent directory.
func WriteBootstrapConfig(output string, cfg Config) error {
	if cfg.StagingExecution || cfg.RequireDeploymentChecks || cfg.StagingNativeServiceBackup ||
		cfg.AllowUnsignedLab || len(cfg.Commands) != 0 || len(cfg.Workflows) != 0 ||
		len(cfg.VersionFiles) != 0 || len(cfg.InstallationRoots) != 0 {
		return errors.New("bootstrap configuration must not authorize execution")
	}
	if err := cfg.Validate(); err != nil {
		return err
	}
	absolute, err := filepath.Abs(output)
	if err != nil {
		return err
	}
	parent := filepath.Dir(absolute)
	if !plainCandidate(parent, true) {
		return errors.New("output parent must be an existing canonical directory")
	}
	f, err := os.CreateTemp(parent, ".runtime-bootstrap-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	enc := json.NewEncoder(f)
	enc.SetIndent("", "  ")
	if err := enc.Encode(cfg); err != nil {
		return err
	}
	if err := f.Sync(); err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Link(f.Name(), absolute); err != nil {
		return fmt.Errorf("publish configuration without overwrite: %w", err)
	}
	dir, err := os.Open(parent)
	if err != nil {
		return fmt.Errorf("configuration published; directory sync failed: %w", err)
	}
	defer dir.Close()
	if err := dir.Sync(); err != nil {
		return fmt.Errorf("configuration published; directory sync failed: %w", err)
	}
	return nil
}
