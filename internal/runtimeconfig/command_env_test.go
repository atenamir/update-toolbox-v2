package runtimeconfig

import "testing"

func TestCommandEnvironmentProvidesFullArgumentVectors(t *testing.T) {
	t.Setenv("TOOLBOX_TARGET_OS", "linux")
	t.Setenv("TOOLBOX_TARGET_ARCH", "amd64")
	t.Setenv("TOOLBOX_BACKUP_DIR", "/tmp")
	t.Setenv("TOOLBOX_COMMANDS_JSON", `{"baadbaan.config-cache":{"executable":"/usr/bin/docker","args":["exec","container name","php","artisan","config:cache"],"timeout_seconds":77}}`)
	t.Setenv("TOOLBOX_WORKFLOWS_JSON", `{"baadbaan":["baadbaan.config-cache"]}`)
	c, err := Load("")
	if err != nil {
		t.Fatal(err)
	}
	cmd := c.Commands["baadbaan.config-cache"]
	if len(cmd.Args) != 5 || cmd.Args[1] != "container name" || cmd.TimeoutSeconds != 77 {
		t.Fatalf("incorrect argument boundaries: %+v", cmd)
	}
	t.Setenv("TOOLBOX_COMMANDS_JSON", `{"bad":{"executable":"/bin/true","unknown":true}}`)
	if _, err := Load(""); err == nil {
		t.Fatal("unknown env field accepted")
	}
}

func TestProductionModeEnvironmentIsExplicit(t *testing.T) {
	t.Setenv("TOOLBOX_PRODUCTION_EXECUTION", "true")
	t.Setenv("TOOLBOX_NATIVE_SERVICE_BACKUP", "true")
	t.Setenv("TOOLBOX_REQUIRE_DEPLOYMENT_CHECKS", "true")
	t.Setenv("TOOLBOX_REQUIRE_BUNDLE_SIGNATURE", "true")
	t.Setenv("TOOLBOX_TARGET_OS", "linux")
	t.Setenv("TOOLBOX_TARGET_ARCH", "amd64")
	t.Setenv("TOOLBOX_BACKUP_DIR", "/tmp")
	t.Setenv("TOOLBOX_STATE_DIR", "/var/lib/update-toolbox/state")
	t.Setenv("TOOLBOX_BUNDLE_ROOT", "/var/lib/update-toolbox/bundles")
	t.Setenv("TOOLBOX_DURABLE_BACKUP_DIR", "/var/lib/update-toolbox/backups")
	t.Setenv("TOOLBOX_BUNDLE_PUBLIC_KEY", "0101010101010101010101010101010101010101010101010101010101010101")
	cfg, err := Load("")
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.ProductionExecution || !cfg.NativeBackupsEnabled() || cfg.StagingExecution {
		t.Fatalf("production environment not applied: %#v", cfg)
	}
}
