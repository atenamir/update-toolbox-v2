package runtimeconfig

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestLoadJSONAndEnvironmentOverrides(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	payload := `{"target":{"os":"linux","arch":"amd64","distro":"ubuntu"},"backup_dir":"/tmp","max_parallel":2,"commands":{"composer":{"executable":"/usr/bin/composer","args":["install","--no-interaction"],"timeout_seconds":120}}}`
	if err := os.WriteFile(path, []byte(payload), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TOOLBOX_MAX_PARALLEL", "4")
	t.Setenv("TOOLBOX_COMMAND_COMPOSER", "/opt/composer")
	config, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if config.MaxParallel != 4 || config.Commands["composer"].Executable != "/opt/composer" || config.Target.Distro != "ubuntu" {
		t.Fatalf("unexpected config: %#v", config)
	}
}

func TestRejectUnknownConfigFields(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte(`{"unexpected":true}`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err == nil {
		t.Fatal("expected unknown-field error")
	}
}

func TestRejectLinuxBackupOutsideTmp(t *testing.T) {
	c := Default()
	c.Target = Target{OS: "linux", Arch: "amd64"}
	c.BackupDir = "/var/backups"
	if err := c.Validate(); err == nil {
		t.Fatal("expected /tmp restriction")
	}
	c.BackupDir = "/tmp"
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestRejectInvalidParallelism(t *testing.T) {
	c := Default()
	c.MaxParallel = 0
	if err := c.Validate(); err == nil {
		t.Fatal("expected max_parallel validation error")
	}
}

func TestRejectInvalidTarget(t *testing.T) {
	c := Default()
	c.Target.OS = "not-an-os"
	if err := c.Validate(); err == nil {
		t.Fatal("expected invalid OS error")
	}
}

func TestHostCompatibility(t *testing.T) {
	host := Host{OS: "linux", Arch: "amd64", Distro: "debian"}
	for _, target := range []Target{
		{OS: "windows", Arch: "amd64"},
		{OS: "linux", Arch: "arm64"},
		{OS: "linux", Arch: "amd64", Distro: "ubuntu"},
	} {
		if Compatible(target, host) == nil {
			t.Fatalf("expected incompatibility for %#v", target)
		}
	}
	if err := Compatible(Target{OS: "linux", Arch: "amd64", Distro: "debian"}, host); err != nil {
		t.Fatal(err)
	}
}

func TestDefaultHostIsValid(t *testing.T) {
	c := Default()
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	if c.Target.OS != runtime.GOOS || c.Target.Arch != runtime.GOARCH {
		t.Fatal("default target should match local development host")
	}
}

func TestRejectUnsafeCommand(t *testing.T) {
	c := Default()
	c.Commands = map[string]Command{"composer": {Executable: "/usr/bin/composer", Args: []string{"ok\nunsafe"}}}
	if err := c.Validate(); err == nil || !strings.Contains(err.Error(), "argument") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestLinuxTargetBackupPathIsHostIndependent(t *testing.T) {
	c := Default()
	c.Target = Target{OS: "linux", Arch: "amd64", Distro: "debian", Family: "debian"}
	c.BackupDir = "/tmp"
	if err := c.Validate(); err != nil {
		t.Fatalf("Linux /tmp must validate on any developer OS: %v", err)
	}
	for _, invalid := range []string{"tmp", "/var/tmp", "C:\\tmp"} {
		c.BackupDir = invalid
		if err := c.Validate(); err == nil {
			t.Fatalf("expected invalid Linux backup dir %q", invalid)
		}
	}
}

func TestJSONWorkflowReferencesConfiguredCommands(t *testing.T) {
	c := Default()
	c.Commands = map[string]Command{"baadbaan.clear": {Executable: "/usr/bin/docker", Args: []string{"compose", "ps"}}}
	c.Workflows = map[string][]string{"baadbaan": {"baadbaan.clear"}}
	if err := c.Validate(); err != nil {
		t.Fatalf("expected valid JSON commands: %v", err)
	}
	c.Workflows = map[string][]string{"baadbaan": {"missing"}}
	if err := c.Validate(); err == nil {
		t.Fatal("undefined workflow command accepted")
	}
	c.Workflows = map[string][]string{"baadbaan": {"baadbaan.clear", "baadbaan.clear"}}
	if err := c.Validate(); err == nil {
		t.Fatal("duplicate workflow command accepted")
	}
	c.Workflows = map[string][]string{"not-a-component": {"baadbaan.clear"}}
	if err := c.Validate(); err == nil {
		t.Fatal("unsupported workflow component accepted")
	}
}

func TestNativeServiceBackupRequiresExplicitDurableStaging(t *testing.T) {
	cfg := Default()
	cfg.StagingNativeServiceBackup = true
	if cfg.Validate() == nil {
		t.Fatal("native backup without staging and durable path accepted")
	}
}

func validProductionConfig() Config {
	cfg := Default()
	cfg.Target = Target{OS: "linux", Arch: "amd64"}
	cfg.BackupDir = "/tmp"
	cfg.StateDir = "/var/lib/update-toolbox/state"
	cfg.BundleRoot = "/var/lib/update-toolbox/bundles"
	cfg.DurableBackupDir = "/var/lib/update-toolbox/backups"
	cfg.BundlePublicKey = strings.Repeat("01", 32)
	cfg.RequireBundleSignature = true
	cfg.RequireDeploymentChecks = true
	cfg.NativeServiceBackup = true
	cfg.ProductionExecution = true
	return cfg
}

func TestProductionExecutionAdmissionIsFailClosed(t *testing.T) {
	valid := validProductionConfig()
	if err := valid.Validate(); err != nil {
		t.Fatalf("valid production admission rejected: %v", err)
	}
	for name, mutate := range map[string]func(*Config){
		"deployment checks": func(c *Config) { c.RequireDeploymentChecks = false },
		"native backup":     func(c *Config) { c.NativeServiceBackup = false },
		"signature":         func(c *Config) { c.RequireBundleSignature = false },
		"state":             func(c *Config) { c.StateDir = "" },
		"bundle inventory":  func(c *Config) { c.BundleRoot = "" },
		"durable backup":    func(c *Config) { c.DurableBackupDir = "" },
	} {
		t.Run(name, func(t *testing.T) {
			cfg := valid

			mutate(&cfg)
			if err := cfg.Validate(); err == nil {
				t.Fatal("incomplete production admission accepted")
			}
		})
	}
	invalid := valid
	invalid.StagingExecution = true
	if err := invalid.Validate(); err == nil {
		t.Fatal("simultaneous staging and production modes accepted")
	}
}
