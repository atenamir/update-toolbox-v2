package runtimeconfig

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const discoveryOutputLimit = 64 << 10

// AdapterSelection records a capability-backed candidate. It is not an
// authorization to mutate a host; the generated bootstrap remains disabled.
type AdapterSelection struct {
	Kind    string `json:"kind"`
	Manager string `json:"manager,omitempty"`
	Service string `json:"service,omitempty"`
}

type DiskCapacity struct {
	Path           string `json:"path"`
	AvailableBytes uint64 `json:"available_bytes"`
}

// CustomerDiscovery contains bounded, non-secret host evidence. Ready is true
// only when discovery itself has no ambiguity; execution still requires an
// approved signing key, credentials and explicit production configuration.
type CustomerDiscovery struct {
	Host             Host                        `json:"host"`
	Root             string                      `json:"root"`
	ComponentRoots   map[string]string           `json:"component_roots"`
	StoragePaths     map[string]string           `json:"storage_paths"`
	BackupPaths      []string                    `json:"backup_path_candidates"`
	ComposeFiles     []string                    `json:"compose_files"`
	ComposeServices  []string                    `json:"compose_services"`
	RunningServices  []string                    `json:"running_services"`
	ServiceStates    map[string]string           `json:"service_states"`
	VersionHints     map[string][]string         `json:"version_file_candidates"`
	Executables      map[string]string           `json:"executables"`
	Capabilities     map[string]string           `json:"capabilities"`
	SelectedAdapters map[string]AdapterSelection `json:"selected_adapters"`
	Disk             DiskCapacity                `json:"disk"`
	Unresolved       []string                    `json:"unresolved"`
	Ready            bool                        `json:"ready_for_configuration"`
}

type discoveryProbe func(context.Context, string, ...string) (string, error)

// DiscoverCustomer inspects only documented read-only host interfaces. It
// never reads environment files, database credentials, release contents or
// customer records, and it never derives an installed version from a name.
func DiscoverCustomer(root string) (CustomerDiscovery, error) {
	return discoverCustomerWithProbe(root, DetectHost(), exec.LookPath, runDiscoveryProbe)
}

// discoverCustomer keeps filesystem-only tests deterministic.
func discoverCustomer(root string, host Host, lookup func(string) (string, error)) (CustomerDiscovery, error) {
	return discoverCustomerWithProbe(root, host, lookup, nil)
}

func discoverCustomerWithProbe(root string, host Host, lookup func(string) (string, error), probe discoveryProbe) (CustomerDiscovery, error) {
	d := CustomerDiscovery{
		Host: host, Root: root, ComponentRoots: map[string]string{}, StoragePaths: map[string]string{},
		ComposeFiles: []string{}, ComposeServices: []string{}, RunningServices: []string{},
		ServiceStates: map[string]string{}, VersionHints: map[string][]string{},
		Executables: map[string]string{}, Capabilities: map[string]string{},
		SelectedAdapters: map[string]AdapterSelection{}, BackupPaths: []string{}, Unresolved: []string{},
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
		if len(d.VersionHints[component.name]) != 1 {
			d.Unresolved = append(d.Unresolved, "select exactly one trusted version file: "+component.name)
		}
	}

	for component, rel := range map[string]string{
		"baadbaan":  "baadbaan_new/storage/app",
		"technical": "services/technical-risk-micro-service/storage/app",
	} {
		candidate := filepath.Join(root, filepath.FromSlash(rel))
		if plainCandidate(candidate, true) {
			d.StoragePaths[component] = candidate
		} else if d.ComponentRoots[component] != "" {
			d.Unresolved = append(d.Unresolved, "storage path unavailable: "+component)
		}
	}
	for _, candidate := range []string{
		filepath.Join(root, "backups"), filepath.Join(root, "backup"),
		"/var/lib/update-toolbox/backups", "/var/backups/update-toolbox",
	} {
		if plainCandidate(candidate, true) {
			d.BackupPaths = append(d.BackupPaths, candidate)
		}
	}
	if len(d.BackupPaths) == 0 {
		d.Unresolved = append(d.Unresolved, "create and approve a dedicated persistent backup path")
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

	for _, name := range []string{"docker", "docker-compose", "git", "supervisorctl", "systemctl"} {
		p, lookupErr := lookup(name)
		if lookupErr == nil && filepath.IsAbs(p) {
			d.Executables[name] = p
		}
	}
	if d.Executables["docker"] == "" || d.Executables["git"] == "" {
		d.Unresolved = append(d.Unresolved, "Docker and Git executables must be verified")
	}

	if bytes, capacityErr := availableBytes(root); capacityErr == nil {
		d.Disk = DiskCapacity{Path: root, AvailableBytes: bytes}
		if bytes < 1<<30 {
			d.Unresolved = append(d.Unresolved, "installation filesystem has less than 1 GiB available")
		}
	} else {
		d.Unresolved = append(d.Unresolved, "disk capacity unavailable")
	}

	if probe != nil {
		probeCustomerCapabilities(&d, probe)
	}
	selectCustomerAdapters(&d)
	d.Ready = len(d.Unresolved) == 0 && len(d.SelectedAdapters) == 5
	return d, nil
}

func probeCustomerCapabilities(d *CustomerDiscovery, probe discoveryProbe) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if docker := d.Executables["docker"]; docker != "" {
		if out, err := probe(ctx, docker, "version", "--format", "{{.Server.Version}}"); err == nil {
			d.Capabilities["docker_engine"] = safeDiscoveryValue(out)
		} else {
			d.Unresolved = append(d.Unresolved, "Docker Engine is unavailable")
		}
		if len(d.ComposeFiles) == 1 {
			if out, err := probe(ctx, docker, "compose", "version", "--short"); err == nil {
				d.Capabilities["docker_compose"] = safeDiscoveryValue(out)
				probeCompose(d, probe, ctx, docker, []string{"compose"})
			} else if standalone := d.Executables["docker-compose"]; standalone != "" {
				if version, standaloneErr := probe(ctx, standalone, "version", "--short"); standaloneErr == nil {
					d.Capabilities["docker_compose"] = safeDiscoveryValue(version)
					probeCompose(d, probe, ctx, standalone, nil)
				} else {
					d.Unresolved = append(d.Unresolved, "Docker Compose is unavailable")
				}
			} else {
				d.Unresolved = append(d.Unresolved, "Docker Compose is unavailable")
			}
		}
	}
	if git := d.Executables["git"]; git != "" {
		if out, err := probe(ctx, git, "--version"); err == nil {
			d.Capabilities["git"] = safeDiscoveryValue(out)
		} else {
			d.Unresolved = append(d.Unresolved, "Git is unavailable")
		}
	}
	if supervisor := d.Executables["supervisorctl"]; supervisor != "" {
		out, err := probe(ctx, supervisor, "status")
		parseServiceStatus(out, "supervisor", d.ServiceStates)
		if err == nil || strings.TrimSpace(out) != "" {
			d.Capabilities["supervisor"] = "available"
		}
	}
	if systemctl := d.Executables["systemctl"]; systemctl != "" {
		for _, service := range []string{"docker", "supervisor", "update-toolbox"} {
			out, err := probe(ctx, systemctl, "is-active", service)
			state := strings.ToLower(strings.TrimSpace(out))
			if state == "" && err != nil {
				continue
			}
			if state == "" {
				state = "unknown"
			}
			d.ServiceStates["systemd:"+service] = state
		}
		d.Capabilities["systemd"] = "available"
	}
}

func probeCompose(d *CustomerDiscovery, probe discoveryProbe, ctx context.Context, executable string, prefix []string) {
	args := append(append([]string{}, prefix...), "-f", d.ComposeFiles[0], "config", "--services")
	out, err := probe(ctx, executable, args...)
	if err != nil {
		d.Unresolved = append(d.Unresolved, "Compose configuration validation failed")
		return
	}
	d.ComposeServices = boundedNames(out)
	args = append(append([]string{}, prefix...), "-f", d.ComposeFiles[0], "ps", "--services", "--status", "running")
	if running, runErr := probe(ctx, executable, args...); runErr == nil {
		d.RunningServices = boundedNames(running)
	}
	running := make(map[string]bool, len(d.RunningServices))
	for _, service := range d.RunningServices {
		running[service] = true
	}
	for _, service := range d.ComposeServices {
		state := "stopped"
		if running[service] {
			state = "running"
		}
		d.ServiceStates["compose:"+service] = state
	}
}

func selectCustomerAdapters(d *CustomerDiscovery) {
	services := make(map[string]bool, len(d.ComposeServices))
	for _, service := range d.ComposeServices {
		services[strings.ToLower(service)] = true
	}
	compose := d.Capabilities["docker_compose"] != ""
	if compose && services["baadbaan_php"] && services["baadbaan_db"] {
		d.SelectedAdapters["baadbaan"] = AdapterSelection{Kind: "docker-compose", Manager: "docker", Service: "baadbaan_php"}
	} else if d.ComponentRoots["baadbaan"] != "" {
		d.Unresolved = append(d.Unresolved, "Baadbaan Compose services are ambiguous")
	}
	if compose && services["technical_risk_php"] && services["technical_risk_db"] {
		d.SelectedAdapters["technical"] = AdapterSelection{Kind: "docker-compose", Manager: "docker", Service: "technical_risk_php"}
	} else if d.ComponentRoots["technical"] != "" {
		d.Unresolved = append(d.Unresolved, "Technical Risk Compose services are ambiguous")
	}
	if compose {
		d.SelectedAdapters["docker"] = AdapterSelection{Kind: "docker-compose", Manager: "docker"}
	}
	for _, name := range []string{"assetdiscovery", "asset-discovery"} {
		if compose && services[name] {
			d.SelectedAdapters["discovery"] = AdapterSelection{Kind: "docker-compose", Manager: "docker", Service: name}
			break
		}
	}
	if d.ComponentRoots["discovery"] != "" && d.SelectedAdapters["discovery"].Kind == "" {
		d.Unresolved = append(d.Unresolved, "Asset Discovery service is ambiguous")
	}
	for key, state := range d.ServiceStates {
		if strings.HasPrefix(key, "supervisor:") && strings.Contains(strings.ToLower(key), "update-toolbox") && strings.EqualFold(state, "running") {
			d.SelectedAdapters["toolbox"] = AdapterSelection{Kind: "supervisor", Manager: "supervisorctl", Service: strings.TrimPrefix(key, "supervisor:")}
			break
		}
	}
	if d.SelectedAdapters["toolbox"].Kind == "" && d.ServiceStates["systemd:update-toolbox"] == "active" {
		d.SelectedAdapters["toolbox"] = AdapterSelection{Kind: "systemd", Manager: "systemctl", Service: "update-toolbox"}
	}
	if d.ComponentRoots["toolbox"] != "" && d.SelectedAdapters["toolbox"].Kind == "" {
		d.Unresolved = append(d.Unresolved, "Update Toolbox service manager is ambiguous")
	}
}

func runDiscoveryProbe(ctx context.Context, executable string, args ...string) (string, error) {
	command := exec.CommandContext(ctx, executable, args...)
	var output boundedDiscoveryOutput
	command.Stdout, command.Stderr = &output, &output
	err := command.Run()
	if ctx.Err() != nil {
		return output.String(), ctx.Err()
	}
	return output.String(), err
}

type boundedDiscoveryOutput struct{ bytes.Buffer }

func (b *boundedDiscoveryOutput) Write(p []byte) (int, error) {
	n := len(p)
	if b.Len() < discoveryOutputLimit {
		remaining := discoveryOutputLimit - b.Len()
		if len(p) > remaining {
			p = p[:remaining]
		}
		_, _ = b.Buffer.Write(p)
	}
	return n, nil
}

func safeDiscoveryValue(value string) string {
	value = strings.TrimSpace(value)
	if len(value) > 256 {
		value = value[:256]
	}
	value = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, value)
	return value
}

func boundedNames(output string) []string {
	seen := map[string]bool{}
	var names []string
	for _, line := range strings.Split(output, "\n") {
		name := strings.TrimSpace(line)
		if name == "" || len(name) > 128 || !validInventoryName.MatchString(name) || seen[name] {
			continue
		}
		seen[name] = true
		names = append(names, name)
		if len(names) == 128 {
			break
		}
	}
	sort.Strings(names)
	return names
}

func parseServiceStatus(output, manager string, states map[string]string) {
	for _, line := range strings.Split(output, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 || len(fields[0]) > 128 {
			continue
		}
		name := strings.TrimSuffix(fields[0], ":")
		if !validInventoryName.MatchString(name) {
			continue
		}
		states[manager+":"+name] = strings.ToLower(fields[1])
	}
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
// configuration. Canonical roots and exact version-file paths are useful
// evidence, but no version value, command, credential or signing key is guessed.
func BootstrapCustomerConfig(d CustomerDiscovery) (Config, error) {
	if d.Host.OS != "linux" {
		return Config{}, errors.New("customer bootstrap requires Linux")
	}
	cfg := Default()
	cfg.Target = Target{OS: d.Host.OS, Arch: d.Host.Arch, Distro: d.Host.Distro, Family: d.Host.Family}
	cfg.BackupDir = "/tmp"
	cfg.StateDir = "/var/lib/update-toolbox/state"
	cfg.BundleRoot = "/var/lib/update-toolbox/bundles"
	cfg.DurableBackupDir = "/var/lib/update-toolbox/backups"
	cfg.LogFile = "/var/lib/update-toolbox/state/updatetoolbox.log"
	cfg.StagingExecution = false
	cfg.InstallationRoots = cloneStringMap(d.ComponentRoots)
	cfg.VersionFiles = map[string]string{}
	for component, candidates := range d.VersionHints {
		if len(candidates) == 1 {
			cfg.VersionFiles[component] = candidates[0]
		}
	}
	return cfg, cfg.Validate()
}

func cloneStringMap(source map[string]string) map[string]string {
	result := make(map[string]string, len(source))
	for key, value := range source {
		result[key] = value
	}
	return result
}

// WriteBootstrapConfig publishes a private file without replacing an existing
// configuration, including a symlink. The caller creates the parent directory.
func WriteBootstrapConfig(output string, cfg Config) error {
	if cfg.StagingExecution || cfg.RequireDeploymentChecks || cfg.StagingNativeServiceBackup ||
		cfg.AllowUnsignedLab || len(cfg.Commands) != 0 || len(cfg.Workflows) != 0 ||
		cfg.BundlePublicKey != "" || cfg.RequireBundleSignature || len(cfg.Services) != 0 || cfg.Organization != nil {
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
