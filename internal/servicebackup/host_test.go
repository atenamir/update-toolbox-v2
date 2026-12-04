package servicebackup

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/atenamir/update-toolbox-v2/internal/runtimeconfig"
)

func TestDockerHostBackupUsesTrustedInventory(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux fake Docker integration")
	}
	root := t.TempDir()
	dockerBin := filepath.Join(root, "bin")
	if err := os.Mkdir(dockerBin, 0700); err != nil {
		t.Fatal(err)
	}
	fakeDocker := filepath.Join(dockerBin, "docker")
	fakeDump := "#!/bin/sh\nprintf '%s\\n' 'CREATE TABLE test_record(id INT);'\n"
	if err := os.WriteFile(fakeDocker, []byte(fakeDump), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dockerBin+":"+os.Getenv("PATH"))
	t.Setenv("TOOLBOX_TEST_DB_PWD", "lab-password")
	compose := filepath.Join(root, "compose.yaml")
	if err := os.WriteFile(compose, []byte("services: {}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	storage := filepath.Join(root, "storage", "app")
	if err := os.MkdirAll(storage, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(storage, "keep.txt"), []byte("important"), 0600); err != nil {
		t.Fatal(err)
	}
	cfg := runtimeconfig.Default()
	cfg.Target = runtimeconfig.Target{OS: runtime.GOOS, Arch: runtime.GOARCH}
	cfg.Services = map[string]runtimeconfig.ServiceInventory{"baadbaan": {
		StorageApp:      storage,
		ComposeFile:     compose,
		DatabaseService: "baadbaan_db",
		DatabaseHost:    "baadbaan_db",
		DatabasePort:    "3306",
		DatabaseName:    "toolbox_lab",
		DatabaseUser:    "root",
		PasswordEnv:     "TOOLBOX_TEST_DB_PWD",
	}}
	snapshot, err := CreateFromHostDocker(context.Background(), cfg, "baadbaan")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(snapshot)
	manifest, err := Verify(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	if manifest.Service != "baadbaan" || len(manifest.Files) != 2 {
		t.Fatalf("unexpected combined backup manifest: %+v", manifest)
	}
	sql, err := os.ReadFile(filepath.Join(snapshot, "database.sql"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(sql), "CREATE TABLE") {
		t.Fatalf("SQL was not captured: %q", sql)
	}
}

func TestDockerHostBackupRequiresCredentialReference(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux host only")
	}
	cfg := runtimeconfig.Default()
	cfg.Services = map[string]runtimeconfig.ServiceInventory{"baadbaan": {
		StorageApp: "/tmp", ComposeFile: "/tmp/not-existing-compose.yaml", DatabaseService: "db",
		DatabaseHost: "localhost", DatabasePort: "3306", DatabaseName: "lab", DatabaseUser: "root",
		PasswordEnv: "TOOLBOX_MISSING_TEST_PASSWORD",
	}}
	t.Setenv("TOOLBOX_MISSING_TEST_PASSWORD", "")
	if _, err := CreateFromHostDocker(context.Background(), cfg, "baadbaan"); err == nil {
		t.Fatal("missing DB credential was not rejected")
	}
}
