package runtimeconfig

import (
	"bytes"
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// Config is shared by the CLI and future HTTP API. No command is executed by loading it.
type Config struct {
	MigrationApprovals map[string]MigrationApproval `json:"migration_approvals,omitempty"`
	AllowUnsignedLab   bool                         `json:"allow_unsigned_lab,omitempty"`
	// RequireDeploymentChecks enables stricter real-host acceptance while
	// retaining the staging-only execution boundary.
	RequireDeploymentChecks    bool                `json:"require_deployment_checks,omitempty"`
	InstallationRoots          map[string]string   `json:"installation_roots,omitempty"`
	RecoveryTimeoutSeconds     int                 `json:"recovery_timeout_seconds,omitempty"`
	OrganizationTimeoutSeconds int                 `json:"organization_timeout_seconds,omitempty"`
	MinFreeSpaceMiB            int                 `json:"min_free_space_mib,omitempty"`
	UpdateTimeoutSeconds       int                 `json:"update_timeout_seconds,omitempty"`
	LogFile                    string              `json:"log_file,omitempty"`
	LogMaxSizeMB               int                 `json:"log_max_size_mb,omitempty"`
	LogMaxBackups              int                 `json:"log_max_backups,omitempty"`
	Organization               *OrganizationConfig `json:"organization,omitempty"`
	StagingNativeServiceBackup bool                `json:"staging_native_service_backup,omitempty"`
	StagingExecution           bool                `json:"staging_execution,omitempty"`
	NativeServiceBackup        bool                `json:"native_service_backup,omitempty"`
	ProductionExecution        bool                `json:"production_execution,omitempty"`
	BundlePublicKey            string              `json:"bundle_public_key,omitempty"`
	RequireBundleSignature     bool                `json:"require_bundle_signature,omitempty"`

	Target             Target                      `json:"target"`
	DurableBackupDir   string                      `json:"durable_backup_dir,omitempty"`
	BackupDir          string                      `json:"backup_dir"`
	StateDir           string                      `json:"state_dir,omitempty"`
	BundleRoot         string                      `json:"bundle_root,omitempty"`
	VersionFiles       map[string]string           `json:"version_files,omitempty"`
	MaxParallel        int                         `json:"max_parallel"`
	Commands           map[string]Command          `json:"commands,omitempty"`
	Workflows          map[string][]string         `json:"workflows,omitempty"`
	Services           map[string]ServiceInventory `json:"services,omitempty"`
	AffectedComponents map[string][]string         `json:"affected_components,omitempty"`
	ProtectedPaths     map[string][]string         `json:"protected_paths,omitempty"`
}

type Target struct {
	OS     string `json:"os"`
	Arch   string `json:"arch"`
	Distro string `json:"distro,omitempty"`
	Family string `json:"family,omitempty"`
}

// Command uses an executable and argument vector, never an interpolated shell string.
type Command struct {
	Executable     string   `json:"executable"`
	Args           []string `json:"args,omitempty"`
	TimeoutSeconds int      `json:"timeout_seconds,omitempty"`
}

var validID = regexp.MustCompile("^[a-z0-9][a-z0-9._+-]*$")
var allowedOS = map[string]bool{
	"linux": true, "windows": true, "freebsd": true, "openbsd": true,
	"netbsd": true, "dragonfly": true, "solaris": true, "aix": true,
}
var allowedArch = map[string]bool{
	"amd64": true, "arm64": true, "386": true, "arm": true, "ppc64": true,
	"ppc64le": true, "s390x": true, "riscv64": true, "mips64": true,
	"mips64le": true,
}

func Default() Config {
	backup := "/tmp"
	if runtime.GOOS == "windows" {
		backup = os.TempDir()
	}
	return Config{
		Target:    Target{OS: runtime.GOOS, Arch: runtime.GOARCH},
		BackupDir: backup, MaxParallel: 2, LogMaxSizeMB: 100, LogMaxBackups: 5, Commands: map[string]Command{}, Workflows: map[string][]string{},
	}
}

// Load reads strict JSON, applies explicitly supported environment overrides,
// then validates. It never silently guesses a remote target's OS.
func Load(path string) (Config, error) {
	c := Default()
	if strings.TrimSpace(path) == "" {
		path = os.Getenv("TOOLBOX_CONFIG")
	}
	if strings.TrimSpace(path) != "" {
		file, err := os.Open(path)
		if err != nil {
			return Config{}, fmt.Errorf("open runtime config: %w", err)
		}
		b, err := io.ReadAll(io.LimitReader(file, (1<<20)+1))
		closeErr := file.Close()
		if err != nil {
			return Config{}, fmt.Errorf("read runtime config: %w", err)
		}
		if closeErr != nil {
			return Config{}, fmt.Errorf("close runtime config: %w", closeErr)
		}
		if len(b) > 1<<20 {
			return Config{}, fmt.Errorf("runtime config exceeds 1 MiB")
		}
		decoder := json.NewDecoder(bytes.NewReader(b))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&c); err != nil {
			return Config{}, fmt.Errorf("parse runtime config: %w", err)
		}
		var extra any
		if err := decoder.Decode(&extra); err != io.EOF {
			return Config{}, fmt.Errorf("runtime config must be one JSON object")
		}
	}
	for _, item := range []struct {
		name string
		dest *string
	}{
		{"TOOLBOX_TARGET_OS", &c.Target.OS},
		{"TOOLBOX_TARGET_ARCH", &c.Target.Arch},
		{"TOOLBOX_LINUX_DISTRO", &c.Target.Distro},
		{"TOOLBOX_LINUX_FAMILY", &c.Target.Family},
		{"TOOLBOX_BACKUP_DIR", &c.BackupDir},
		{"TOOLBOX_DURABLE_BACKUP_DIR", &c.DurableBackupDir},
		{"TOOLBOX_BUNDLE_PUBLIC_KEY", &c.BundlePublicKey},
		{"TOOLBOX_STATE_DIR", &c.StateDir},
		{"TOOLBOX_LOG_FILE", &c.LogFile},
		{"TOOLBOX_BUNDLE_ROOT", &c.BundleRoot},
	} {
		if value, ok := os.LookupEnv(item.name); ok {
			*item.dest = value
		}
	}
	if value, ok := os.LookupEnv("TOOLBOX_MAX_PARALLEL"); ok {
		n, err := strconv.Atoi(value)
		if err != nil {
			return Config{}, fmt.Errorf("TOOLBOX_MAX_PARALLEL: %w", err)
		}
		c.MaxParallel = n
	}
	for _, item := range []struct {
		name string
		dest *int
	}{
		{"TOOLBOX_LOG_MAX_SIZE_MB", &c.LogMaxSizeMB},
		{"TOOLBOX_LOG_MAX_BACKUPS", &c.LogMaxBackups},
		{"TOOLBOX_UPDATE_TIMEOUT_SECONDS", &c.UpdateTimeoutSeconds},
		{"TOOLBOX_RECOVERY_TIMEOUT_SECONDS", &c.RecoveryTimeoutSeconds},
		{"TOOLBOX_ORGANIZATION_TIMEOUT_SECONDS", &c.OrganizationTimeoutSeconds},
		{"TOOLBOX_MIN_FREE_SPACE_MIB", &c.MinFreeSpaceMiB},
	} {
		if raw, ok := os.LookupEnv(item.name); ok {
			n, err := strconv.Atoi(raw)
			if err != nil || n < 1 {
				return Config{}, fmt.Errorf("%s must be a positive integer", item.name)
			}
			*item.dest = n
		}
	}
	if err := applyCommandEnvironment(&c); err != nil {
		return Config{}, err
	}
	for name, cmd := range c.Commands {
		key := "TOOLBOX_COMMAND_" + strings.ToUpper(name)
		if value, ok := os.LookupEnv(key); ok {
			cmd.Executable = value
			c.Commands[name] = cmd
		}
	}
	if err := c.Validate(); err != nil {
		return Config{}, err
	}
	return c, nil
}

func (c Config) UpdateTimeout() time.Duration {
	if c.UpdateTimeoutSeconds == 0 {
		return 25 * time.Minute
	}
	return time.Duration(c.UpdateTimeoutSeconds) * time.Second
}

func (c Config) RecoveryTimeout() time.Duration {
	if c.RecoveryTimeoutSeconds == 0 {
		return 30 * time.Minute
	}
	return time.Duration(c.RecoveryTimeoutSeconds) * time.Second
}
func (c Config) OrganizationTimeout() time.Duration {
	if c.OrganizationTimeoutSeconds == 0 {
		return 20 * time.Minute
	}
	return time.Duration(c.OrganizationTimeoutSeconds) * time.Second
}

func (c Config) ExecutionEnabled() bool {
	return c.StagingExecution || c.ProductionExecution
}

func (c Config) NativeBackupsEnabled() bool {
	return c.StagingNativeServiceBackup || c.NativeServiceBackup
}

func (c Config) Validate() error {
	if err := c.validateMigrationApprovals(); err != nil {
		return err
	}
	if c.StagingExecution && c.ProductionExecution {
		return fmt.Errorf("staging_execution and production_execution are mutually exclusive")
	}
	if c.StagingNativeServiceBackup && c.NativeServiceBackup {
		return fmt.Errorf("staging and production native backup modes are mutually exclusive")
	}
	if c.AllowUnsignedLab && (!c.StagingExecution || c.RequireBundleSignature || c.BundlePublicKey != "" || c.RequireDeploymentChecks || c.StagingNativeServiceBackup || len(c.InstallationRoots) > 0) {
		return fmt.Errorf("unsigned execution is restricted to explicit isolated adapter-only lab")
	}
	if c.RequireDeploymentChecks && (!c.ExecutionEnabled() || c.Target.OS != "linux" || !c.RequireBundleSignature || c.BundlePublicKey == "") {
		return fmt.Errorf("deployment acceptance requires signed Linux execution")
	}
	if c.ProductionExecution && (!c.RequireDeploymentChecks || !c.NativeServiceBackup || !c.RequireBundleSignature || c.BundlePublicKey == "" || c.StateDir == "" || c.DurableBackupDir == "" || c.BundleRoot == "") {
		return fmt.Errorf("production execution requires deployment checks, signed bundles, native backups, and persistent state, bundle and backup directories")
	}
	for component, root := range c.InstallationRoots {
		switch component {
		case "baadbaan", "technical", "docker", "toolbox", "discovery":
		default:
			return fmt.Errorf("unknown installation root component %q", component)
		}
		if c.Target.OS != "linux" || !path.IsAbs(root) || path.Clean(root) != root || root == "/" || strings.ContainsAny(root, "\\\x00\r\n") {
			return fmt.Errorf("invalid installation root for %q", component)
		}
	}
	if c.RecoveryTimeoutSeconds < 0 || c.RecoveryTimeoutSeconds > 86400 || c.OrganizationTimeoutSeconds < 0 || c.OrganizationTimeoutSeconds > 86400 {
		return fmt.Errorf("operation timeout must be at most 86400 seconds")
	}
	if c.MinFreeSpaceMiB < 0 || c.MinFreeSpaceMiB > 1048576 {
		return fmt.Errorf("invalid minimum free disk space")
	}
	if c.UpdateTimeoutSeconds < 0 || c.UpdateTimeoutSeconds > 86400 {
		return fmt.Errorf("update timeout must be at most 86400 seconds")
	}
	if c.LogMaxSizeMB < 0 || c.LogMaxSizeMB > 1024 || c.LogMaxBackups < 0 || c.LogMaxBackups > 30 {
		return fmt.Errorf("invalid update log rotation limits")
	}
	if c.LogFile != "" && (c.Target.OS != "linux" || !path.IsAbs(c.LogFile) || path.Clean(c.LogFile) != c.LogFile || strings.ContainsAny(c.LogFile, "\\\x00\r\n") || !strings.HasSuffix(c.LogFile, ".log")) {
		return fmt.Errorf("log_file must be a clean absolute Linux file path")
	}
	if c.StagingNativeServiceBackup && (!c.StagingExecution || c.DurableBackupDir == "" || c.Target.OS != "linux") {
		return fmt.Errorf("native service backup requires explicit Linux staging mode and durable_backup_dir")
	}
	if c.NativeServiceBackup && (!c.ProductionExecution || c.DurableBackupDir == "" || c.Target.OS != "linux") {
		return fmt.Errorf("native service backup requires explicit Linux production mode and durable_backup_dir")
	}
	if c.RequireBundleSignature && c.BundlePublicKey == "" {
		return fmt.Errorf("require_bundle_signature needs a trusted bundle_public_key")
	}
	if c.BundlePublicKey != "" {
		key, err := hex.DecodeString(c.BundlePublicKey)
		if err != nil || len(key) != ed25519.PublicKeySize {
			return fmt.Errorf("bundle_public_key must be a 32-byte Ed25519 public key in hex")
		}
	}
	if !allowedOS[c.Target.OS] {
		return fmt.Errorf("unsupported target OS %q", c.Target.OS)
	}
	if !allowedArch[c.Target.Arch] {
		return fmt.Errorf("unsupported target architecture %q", c.Target.Arch)
	}
	if c.Target.Distro != "" && (c.Target.OS != "linux" || !validID.MatchString(c.Target.Distro)) {
		return fmt.Errorf("invalid Linux distribution %q", c.Target.Distro)
	}
	if c.Target.Family != "" {
		if c.Target.OS != "linux" || !validLinuxFamily(c.Target.Family) {
			return fmt.Errorf("unsupported Linux family %q", c.Target.Family)
		}
		if c.Target.Distro != "" {
			inferred := linuxFamily(c.Target.Distro, nil)
			if inferred != "" && inferred != c.Target.Family {
				return fmt.Errorf("Linux distro %q conflicts with family %q", c.Target.Distro, c.Target.Family)
			}
		}
	}
	if c.MaxParallel < 1 || c.MaxParallel > 32 {
		return fmt.Errorf("max_parallel must be from 1 to 32")
	}
	// Validate the backup path using the *target* OS conventions, not
	// those of the developer's host (for example, Windows rejects "/tmp").
	if c.Target.OS == "windows" {
		if c.BackupDir == "" || !filepath.IsAbs(c.BackupDir) {
			return fmt.Errorf("backup_dir must be an absolute Windows path")
		}
	} else {
		if c.BackupDir == "" || !path.IsAbs(c.BackupDir) || strings.Contains(c.BackupDir, "\\") {
			return fmt.Errorf("backup_dir must be an absolute POSIX path")
		}
	}
	// State is durable operational metadata, distinct from temporary backup
	// workspace. A configured Linux state path must not use volatile /tmp.
	if c.StateDir != "" {
		if c.Target.OS == "windows" {
			if !filepath.IsAbs(c.StateDir) {
				return fmt.Errorf("state_dir must be an absolute Windows path")
			}
		} else {
			if !path.IsAbs(c.StateDir) || strings.Contains(c.StateDir, "\\") {
				return fmt.Errorf("state_dir must be an absolute POSIX path")
			}
			cleaned := path.Clean(c.StateDir)
			if cleaned == "/" || cleaned == "/tmp" || strings.HasPrefix(cleaned, "/tmp/") ||
				cleaned == "/run" || strings.HasPrefix(cleaned, "/run/") ||
				cleaned == "/var/tmp" || strings.HasPrefix(cleaned, "/var/tmp/") ||
				cleaned == "/dev/shm" || strings.HasPrefix(cleaned, "/dev/shm/") {
				return fmt.Errorf("state_dir must reside on a persistent host filesystem")
			}
		}
	}
	// Operator-approved API filesystem scope. These are resolved against
	// a trusted local config and never supplied as executable commands by HTTP.
	if c.BundleRoot != "" {
		if c.Target.OS == "windows" {
			if !filepath.IsAbs(c.BundleRoot) {
				return fmt.Errorf("bundle_root must be absolute")
			}
		} else if !path.IsAbs(c.BundleRoot) || strings.Contains(c.BundleRoot, "\\") {
			return fmt.Errorf("bundle_root must be an absolute POSIX path")
		}
	}
	for component, versionPath := range c.VersionFiles {
		switch component {
		case "baadbaan", "technical", "docker", "toolbox", "discovery":
		default:
			return fmt.Errorf("unknown version file component %q", component)
		}
		if c.Target.OS == "windows" {
			if !filepath.IsAbs(versionPath) {
				return fmt.Errorf("version file for %q must be absolute", component)
			}
		} else if !path.IsAbs(versionPath) || strings.Contains(versionPath, "\\") {
			return fmt.Errorf("version file for %q must be an absolute POSIX path", component)
		}
	}
	// Legacy temporary backups remain /tmp. Operation-bound recovery data
	// has a separate trusted persistent directory.
	if c.DurableBackupDir != "" {
		p := path.Clean(c.DurableBackupDir)
		if c.Target.OS != "linux" || !path.IsAbs(p) || p == "/" || strings.Contains(p, "\\") {
			return fmt.Errorf("durable_backup_dir must be a dedicated Linux absolute path")
		}
		for _, v := range []string{"/tmp", "/var/tmp", "/run", "/dev/shm"} {
			if p == v || strings.HasPrefix(p, v+"/") {
				return fmt.Errorf("durable_backup_dir must not be volatile")
			}
		}
	}
	// All Linux legacy temporary backups must stay under /tmp.
	if c.Target.OS == "linux" && path.Clean(c.BackupDir) != "/tmp" {
		return fmt.Errorf("Linux backup_dir must be /tmp")
	}
	for name, command := range c.Commands {
		if !validID.MatchString(name) {
			return fmt.Errorf("invalid command key %q", name)
		}
		if strings.TrimSpace(command.Executable) == "" || strings.ContainsAny(command.Executable, "\x00\r\n") {
			return fmt.Errorf("invalid executable for command %q", name)
		}
		if command.TimeoutSeconds < 0 || command.TimeoutSeconds > 86400 {
			return fmt.Errorf("invalid timeout for command %q", name)
		}
		for _, arg := range command.Args {
			if strings.ContainsAny(arg, "\x00\r\n") {
				return fmt.Errorf("invalid argument for command %q", name)
			}
		}
	}
	for component, steps := range c.Workflows {
		switch component {
		case "baadbaan", "technical", "docker", "toolbox", "discovery":
		default:
			return fmt.Errorf("unknown workflow component %q", component)
		}
		if len(steps) == 0 || len(steps) > 64 {
			return fmt.Errorf("workflow %q must have 1..64 steps", component)
		}
		seen := map[string]bool{}
		for _, name := range steps {
			if !validID.MatchString(name) {
				return fmt.Errorf("invalid workflow command name %q", name)
			}
			if seen[name] {
				return fmt.Errorf("duplicate command %q in workflow %q", name, component)
			}
			seen[name] = true
			if _, exists := c.Commands[name]; !exists {
				return fmt.Errorf("workflow %q references undefined command %q", component, name)
			}
		}
	}
	if err := c.validateAffectedComponents(); err != nil {
		return err
	}
	if err := c.validateProtectedPaths(); err != nil {
		return err
	}
	if err := c.validateServiceInventory(); err != nil {
		return err
	}
	return c.validateOrganization()
}

// Host identifies the machine running the CLI/API; it is not the package target.
type Host struct {
	OS        string `json:"os"`
	Arch      string `json:"arch"`
	Distro    string `json:"distro,omitempty"`
	Family    string `json:"family,omitempty"`
	VersionID string `json:"version_id,omitempty"`
}

func DetectHost() Host {
	h := Host{OS: runtime.GOOS, Arch: runtime.GOARCH}
	if h.OS != "linux" {
		return h
	}
	b, err := os.ReadFile("/etc/os-release")
	if err != nil {
		b, err = os.ReadFile("/usr/lib/os-release")
		if err != nil {
			return h
		}
	}
	identified := ParseOSRelease(b)
	identified.OS = h.OS
	identified.Arch = h.Arch
	return identified
}

// Compatible refuses mismatching OS/arch, selected family or exact distribution.
func Compatible(target Target, host Host) error {
	if target.OS != host.OS || target.Arch != host.Arch {
		return fmt.Errorf("patch targets %s/%s but host is %s/%s", target.OS, target.Arch, host.OS, host.Arch)
	}
	if target.Family != "" && target.Family != host.Family {
		return fmt.Errorf("patch requires Linux family %q but host is %q", target.Family, host.Family)
	}
	if target.Distro != "" && target.Distro != host.Distro {
		return fmt.Errorf("patch targets Linux distro %q but host is %q", target.Distro, host.Distro)
	}
	return nil
}
