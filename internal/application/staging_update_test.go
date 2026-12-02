package application

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/atenamir/update-toolbox-v2/internal/orchestrator"
	"github.com/atenamir/update-toolbox-v2/internal/runtimeconfig"
)

func TestStagingUpdateRequiresOptIn(t *testing.T) {
	if _, err := (Service{}).RunStagingUpdate(context.Background(), runtimeconfig.Default(), ""); err == nil {
		t.Fatal("execution without explicit opt-in")
	}
}

func TestStagingUpdateAndCompensation(t *testing.T) {
	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" || runtimeconfig.DetectHost().Family != "debian" {
		t.Skip("Linux amd64 Debian-family staging fixture")
	}
	bundle := testBundle(t)
	for _, fail := range []bool{false, true} {
		name := "success"
		if fail {
			name = "compensation"
		}
		t.Run(name, func(t *testing.T) {
			state, err := os.MkdirTemp(".", ".staging-test-*")
			if err != nil {
				t.Fatal(err)
			}
			defer os.RemoveAll(state)
			state, err = filepath.Abs(state)
			if err != nil {
				t.Fatal(err)
			}
			versionPath := filepath.Join(t.TempDir(), "version.txt")
			if err := os.WriteFile(versionPath, []byte("v1.0.0\n"), 0600); err != nil {
				t.Fatal(err)
			}
			cfg := runtimeconfig.Default()
			cfg.StagingExecution = true
			cfg.StateDir = state
			cfg.VersionFiles = map[string]string{"baadbaan": versionPath}
			cfg.Workflows = map[string][]string{"baadbaan": orchestrator.CheckV1Coverage("baadbaan", nil).Required}
			for _, name := range cfg.Workflows["baadbaan"] {
				cfg.Commands[name] = runtimeconfig.Command{Executable: "/bin/true"}
			}
			for _, suffix := range []string{"maintenance-enter", "maintenance-exit", "health-check"} {
				cfg.Commands["baadbaan."+suffix] = runtimeconfig.Command{Executable: "/bin/true"}
			}
			cfg.Commands["baadbaan.snapshot-backup"] = runtimeconfig.Command{Executable: "/bin/cp", Args: []string{"{version_file}", "{operation_dir}"}}
			cfg.Commands["baadbaan.rollback"] = runtimeconfig.Command{Executable: "/bin/sh", Args: []string{"-c", "cp -- \"$1/version.txt\" \"$2\"", "rollback", "{operation_dir}", "{version_file}"}}
			cfg.Commands["baadbaan.files-apply"] = runtimeconfig.Command{Executable: "/bin/sh", Args: []string{"-c", "printf '%s\\n' \"$1\" > \"$2\"", "apply", "{to_version}", "{version_file}"}}
			if fail {
				cfg.Commands["baadbaan.health-check"] = runtimeconfig.Command{Executable: "/bin/false"}
			}
			result, err := (Service{}).RunStagingUpdate(context.Background(), cfg, bundle)
			want := "v1.1.0\n"
			if fail {
				want = "v1.0.0\n"
				if err == nil || result.State.Status != orchestrator.ExecutionFailed {
					t.Fatalf("expected failed operation: %+v %v", result, err)
				}
				if _, err := os.Stat(filepath.Join(result.Workspace, "recovery-status.txt")); err != nil {
					t.Fatal(err)
				}
			} else if err != nil || result.State.Status != orchestrator.ExecutionSucceeded {
				t.Fatalf("expected successful operation: %+v %v", result, err)
			}
			got, err := os.ReadFile(versionPath)
			if err != nil || string(got) != want {
				t.Fatalf("version=%q err=%v want=%q", got, err, want)
			}
		})
	}
}
