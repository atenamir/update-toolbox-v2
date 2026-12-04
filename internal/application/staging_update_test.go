package application

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/atenamir/update-toolbox-v2/internal/orchestrator"
	"github.com/atenamir/update-toolbox-v2/internal/patch"
	"github.com/atenamir/update-toolbox-v2/internal/runtimeconfig"
	"github.com/atenamir/update-toolbox-v2/internal/version"
	"github.com/atenamir/update-toolbox-v2/internal/workflow"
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
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	_, digest, err := patch.ReadVerifiedBundleIdentity(bundle)
	if err != nil {
		t.Fatal(err)
	}
	signature, err := patch.BundleSignature(digest, private.Seed())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bundle+".sig", signature, 0600); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"success", "compensation", "backup-failure", "release-failure", "rollback-health-failure", "public-health-failure"} {
		fail := name != "success"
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
			cfg.BundlePublicKey = hex.EncodeToString(public)
			cfg.StateDir = state
			cfg.LogFile = filepath.Join(state, "updatetoolbox.log")
			cfg.VersionFiles = map[string]string{"baadbaan": versionPath}
			cfg.Workflows = map[string][]string{"baadbaan": orchestrator.CheckV1Coverage("baadbaan", nil).Required}
			for _, name := range cfg.Workflows["baadbaan"] {
				cfg.Commands[name] = runtimeconfig.Command{Executable: "/bin/true"}
			}
			for _, suffix := range []string{"maintenance-enter", "internal-start", "maintenance-exit", "health-check", "rollback-health-check"} {
				cfg.Commands["baadbaan."+suffix] = runtimeconfig.Command{Executable: "/bin/true"}
			}
			publicMarker := filepath.Join(state, "public-probe")
			cfg.Commands["baadbaan.public-health-check"] = runtimeconfig.Command{Executable: "/usr/bin/touch", Args: []string{publicMarker}}
			cfg.Commands["baadbaan.snapshot-backup"] = runtimeconfig.Command{Executable: "/bin/sh", Args: []string{"-c", "printf 'SECRET_FIXTURE_PASSWORD'; printf 'SECRET_FIXTURE_TOKEN' >&2; cp -- \"$1\" \"$2\"", "backup", "{version_file}", "{operation_dir}"}}
			cfg.Commands["baadbaan.rollback"] = runtimeconfig.Command{Executable: "/bin/sh", Args: []string{"-c", "cp -- \"$1/version.txt\" \"$2\"", "rollback", "{operation_dir}", "{version_file}"}}
			cfg.Commands["baadbaan.files-apply"] = runtimeconfig.Command{Executable: "/bin/sh", Args: []string{"-c", "printf '%s\\n' \"$1\" > \"$2\"", "apply", "{to_version}", "{version_file}"}}
			if name == "backup-failure" {
				cfg.Commands["baadbaan.snapshot-backup"] = runtimeconfig.Command{Executable: "/bin/false"}
				cfg.Commands["baadbaan.rollback"] = runtimeconfig.Command{Executable: "/bin/false"}
			} else if name == "release-failure" {
				cfg.Commands["baadbaan.maintenance-exit"] = runtimeconfig.Command{Executable: "/bin/false"}
			} else if name == "public-health-failure" {
				cfg.Commands["baadbaan.public-health-check"] = runtimeconfig.Command{Executable: "/bin/false"}
			} else if fail {
				cfg.Commands["baadbaan.health-check"] = runtimeconfig.Command{Executable: "/bin/false"}
				if name == "rollback-health-failure" {
					cfg.Commands["baadbaan.rollback-health-check"] = runtimeconfig.Command{Executable: "/bin/false"}
				}
			}
			if err := os.WriteFile(bundle+".sig", make([]byte, ed25519.SignatureSize), 0600); err != nil {
				t.Fatal(err)
			}
			if rejected, err := (Service{}).RunStagingUpdate(context.Background(), cfg, bundle); err == nil || rejected.OperationID != "" {
				t.Fatal("invalid signature reached operation engine")
			}
			if err := os.WriteFile(bundle+".sig", signature, 0600); err != nil {
				t.Fatal(err)
			}
			result, err := (Service{}).RunStagingUpdate(context.Background(), cfg, bundle)
			logBytes, logErr := os.ReadFile(cfg.LogFile)
			if logErr != nil {
				t.Fatal(logErr)
			}
			logText := string(logBytes)
			for _, word := range []string{"Patch authentication failed", "Patch extracting", "Patch extracted", "Update started", "Get backup", "exit=", "Operation ID: " + result.OperationID} {
				if !strings.Contains(logText, word) {
					t.Fatalf("missing log event %q", word)
				}
			}
			if strings.Contains(logText, "SECRET_FIXTURE") {
				t.Fatal("sensitive command output leaked")
			}
			if fail {
				if strings.Contains(logText, "100%") || !strings.Contains(logText, "Update process failed") || !strings.Contains(logText, "Recovery / rollback evaluation started") {
					t.Fatal("incorrect failure log")
				}
			} else {
				if !strings.Contains(logText, "100%") || !strings.Contains(logText, "Update process succeeded") {
					t.Fatal("missing success log")
				}
				if _, err := (Service{}).RunStagingUpdate(context.Background(), cfg, bundle); !errors.Is(err, version.ErrSameVersion) {
					t.Fatalf("same-version check: %v", err)
				}
				repeated, err := os.ReadFile(cfg.LogFile)
				if err != nil || !strings.Contains(string(repeated), "You are already using this version.") {
					t.Fatal("missing repeated version message")
				}
			}
			want := "v1.1.0\n"
			if fail {
				want = "v1.0.0\n"
				if name == "release-failure" || name == "public-health-failure" {
					want = "v1.1.0\n"
				}
				if err == nil || result.State.Status != orchestrator.ExecutionFailed {
					t.Fatalf("expected failed operation: %+v %v", result, err)
				}
				if _, err := os.Stat(filepath.Join(result.Workspace, "recovery-status.txt")); err != nil {
					t.Fatal(err)
				}
			} else if err != nil || result.State.Status != orchestrator.ExecutionSucceeded {
				t.Fatalf("expected successful operation: %+v %v", result, err)
			}
			if name == "success" || name == "compensation" || name == "backup-failure" {
				if _, err := os.Stat(publicMarker); err != nil {
					t.Fatalf("public probe not executed: %v", err)
				}
			}
			bound, err := os.ReadFile(filepath.Join(result.Workspace, "operation-id"))
			if err != nil || string(bound) != result.OperationID+"\n" {
				t.Fatalf("workspace not linked to journal: %q %v", bound, err)
			}
			if name == "backup-failure" {
				status, err := os.ReadFile(filepath.Join(result.Workspace, "recovery-status.txt"))
				if err != nil || string(status) != "compensation completed; manual reconciliation required\n" {
					t.Fatalf("backup failure incorrectly attempted rollback: %q %v", status, err)
				}
			}
			if name == "compensation" || name == "release-failure" || name == "public-health-failure" {
				if err := RecoverStagingOperation(context.Background(), cfg, result.OperationID); err == nil {
					t.Fatal("destructive recovery retried after traffic release")
				}
				if err := RecoverStagingOperation(context.Background(), cfg, "wrong-operation"); err == nil {
					t.Fatal("wrong recovery ID accepted")
				}
			}
			if name == "rollback-health-failure" {
				if _, err := os.Lstat(filepath.Join(result.Workspace, "recovery-traffic-release")); !os.IsNotExist(err) {
					t.Fatalf("traffic released despite failed rollback health: %v", err)
				}
			}
			got, err := os.ReadFile(versionPath)
			if err != nil || string(got) != want {
				t.Fatalf("version=%q err=%v want=%q", got, err, want)
			}
			if name == "release-failure" || name == "public-health-failure" || name == "rollback-health-failure" {
				if err := ReconcileStagingOperation(cfg, result.OperationID); err == nil {
					t.Fatal("unsafe operation reconciled")
				}
				if name == "release-failure" || name == "public-health-failure" {
					cfg.Commands["baadbaan.public-health-check"] = runtimeconfig.Command{Executable: "/bin/false"}
					if err := ReconcileForwardStaging(context.Background(), cfg, result.OperationID); err == nil {
						t.Fatal("unhealthy release reconciled")
					}
					cfg.Commands["baadbaan.public-health-check"] = runtimeconfig.Command{Executable: "/bin/true"}
					if err := ReconcileForwardStaging(context.Background(), cfg, result.OperationID); err != nil {
						t.Fatal(err)
					}
					if _, err := CurrentOperation(cfg); !os.IsNotExist(err) {
						t.Fatalf("forward operation still current: %v", err)
					}
				}
			} else if fail {
				if err := ReconcileStagingOperation(cfg, "wrong-operation"); err == nil {
					t.Fatal("wrong reconciliation ID accepted")
				}
				receipt := filepath.Join(result.Workspace, "recovery-status.txt")
				original := receipt + ".original"
				if err := os.Rename(receipt, original); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(original, receipt); err != nil {
					t.Fatal(err)
				}
				if err := ReconcileStagingOperation(cfg, result.OperationID); err == nil {
					t.Fatal("symlinked recovery receipt accepted")
				}
				if err := os.Remove(receipt); err != nil {
					t.Fatal(err)
				}
				if err := os.Rename(original, receipt); err != nil {
					t.Fatal(err)
				}
				if err := ReconcileStagingOperation(cfg, result.OperationID); err != nil {
					t.Fatal(err)
				}
				if _, err := CurrentOperation(cfg); !os.IsNotExist(err) {
					t.Fatalf("reconciled operation still current: %v", err)
				}
				if _, err := os.Stat(filepath.Join(state, "reconciled", result.OperationID+".json")); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}

func TestRecoveryPlanChecksumRejectsCorruption(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux recovery persistence")
	}
	dir := t.TempDir()
	runner := &stagingRunner{workspace: dir}
	if err := runner.saveRecoveryPlan("operation-fixture"); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if _, err := readRecoveryPlan(root, "recovery-plan.json"); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "recovery-plan.json")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	data = append(data, ' ')
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := readRecoveryPlan(root, "recovery-plan.json"); err == nil {
		t.Fatal("corrupted recovery plan accepted")
	}
}

func TestRecoveryWorkspaceIgnoresUnboundCrashArtifacts(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux recovery persistence")
	}
	state := t.TempDir()
	orphan := filepath.Join(state, "update-orphan")
	if err := os.Mkdir(orphan, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(orphan, "recovery-plan.json"), []byte("partial"), 0600); err != nil {
		t.Fatal(err)
	}
	bound := filepath.Join(state, "update-bound")
	if err := os.Mkdir(bound, 0700); err != nil {
		t.Fatal(err)
	}
	r := &stagingRunner{workspace: bound}
	if err := r.BindOperation("operation-fixture"); err != nil {
		t.Fatal(err)
	}
	_, found, err := findRecoveryWorkspace(state, "operation-fixture")
	if err != nil || found != bound {
		t.Fatalf("unbound crash prevented recovery: %q %v", found, err)
	}
}

func TestUncertainExternalExecutionBlocksAutomaticCompensation(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux durable recovery")
	}
	dir := t.TempDir()
	r := stagingRunner{workspace: dir, externalExecutionUncertain: true, mutationStarted: true, entered: []string{"baadbaan"}, backedUp: []string{"baadbaan"}}
	if err := r.RecoverFailure(context.Background()); err == nil {
		t.Fatal("uncertain writer allowed compensation")
	}
	data, err := os.ReadFile(filepath.Join(dir, "recovery-status.txt"))
	if err != nil || string(data) != "external termination unverified; offline operator recovery required\n" {
		t.Fatalf("unexpected receipt %q %v", data, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "recovery-traffic-release")); !os.IsNotExist(err) {
		t.Fatal("traffic release attempted")
	}
}

func TestCompensationStopsAfterFailedRestore(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux durable recovery")
	}
	dir := t.TempDir()
	marker := filepath.Join(dir, "unsafe-second-restore")
	r := stagingRunner{workspace: dir, mutationStarted: true, entered: []string{"baadbaan", "technical"}, backedUp: []string{"baadbaan", "technical"}, commands: map[string]workflow.Plan{}}
	add := func(name, component, executable string, args ...string) {
		r.commands[name] = workflow.Plan{Component: component, Steps: []workflow.Step{{Name: name, Executable: executable, Args: args, TimeoutSeconds: 5}}}
	}
	add("baadbaan.maintenance-enter", "baadbaan", "/bin/true")
	add("technical.maintenance-enter", "technical", "/bin/true")
	add("technical.rollback", "technical", "/bin/false")
	add("baadbaan.rollback", "baadbaan", "/usr/bin/touch", marker)
	if err := r.RecoverFailure(context.Background()); err == nil {
		t.Fatal("failed compensation accepted")
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("continued restoring other database after failure")
	}
	if _, err := os.Stat(filepath.Join(dir, "recovery-traffic-release")); !os.IsNotExist(err) {
		t.Fatal("traffic release attempted")
	}
}

func TestNativeSnapshotBarrierPreventsMutationAndPartialCompensation(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux native snapshot barrier")
	}
	dir := t.TempDir()
	marker := filepath.Join(dir, "mutation")
	cfg := runtimeconfig.Default()
	cfg.DurableBackupDir = dir
	cfg.Services = map[string]runtimeconfig.ServiceInventory{"baadbaan": {DatabaseName: "fixture"}}
	r := stagingRunner{workspace: dir, operationID: "operation-fixture", nativeConfig: &cfg,
		entered: []string{"baadbaan"}, backedUp: []string{"baadbaan"}, sources: map[string]string{"baadbaan": "1.0.0"}, commands: map[string]workflow.Plan{}}
	plan := func(name, executable string, args ...string) workflow.Plan {
		return workflow.Plan{Component: "baadbaan", Steps: []workflow.Step{{Name: name, Executable: executable, Args: args, TimeoutSeconds: 5}}}
	}
	r.commands["baadbaan.database-migrate"] = plan("baadbaan.database-migrate", "/usr/bin/touch", marker)
	r.commands["baadbaan.maintenance-enter"] = plan("baadbaan.maintenance-enter", "/bin/true")
	r.commands["baadbaan.writer-fence-check"] = plan("baadbaan.writer-fence-check", "/bin/true")
	r.commands["baadbaan.rollback"] = plan("baadbaan.rollback", "/usr/bin/touch", marker)
	err := r.RunStep(context.Background(), orchestrator.Step{Component: "baadbaan", Action: orchestrator.ActionApply, Command: "baadbaan.database-migrate"})
	if err == nil || r.mutationStarted {
		t.Fatal("missing snapshot allowed mutation")
	}
	r.mutationStarted = true
	if err := r.RecoverFailure(context.Background()); err == nil {
		t.Fatal("missing snapshot allowed compensation")
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("unsafe mutation or restore executed")
	}
	if _, err := os.Stat(filepath.Join(dir, "recovery-traffic-release")); !os.IsNotExist(err) {
		t.Fatal("traffic released despite missing snapshot")
	}
}

func TestNativeBackupRequiresIndependentWriterFence(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux native writer fence")
	}
	dir := t.TempDir()
	marker := filepath.Join(dir, "snapshot-started")
	cfg := runtimeconfig.Default()
	cfg.Services = map[string]runtimeconfig.ServiceInventory{"baadbaan": {DatabaseName: "fixture"}}
	r := stagingRunner{workspace: dir, operationID: "operation-fixture", nativeConfig: &cfg,
		sources: map[string]string{"baadbaan": "1.0.0"}, commands: map[string]workflow.Plan{}}
	r.commands["baadbaan.snapshot-backup"] = workflow.Plan{Component: "baadbaan", Steps: []workflow.Step{{Name: "baadbaan.snapshot-backup", Executable: "/usr/bin/touch", Args: []string{marker}, TimeoutSeconds: 5}}}
	r.commands["baadbaan.writer-fence-check"] = workflow.Plan{Component: "baadbaan", Steps: []workflow.Step{{Name: "baadbaan.writer-fence-check", Executable: "/bin/false", TimeoutSeconds: 5}}}
	err := r.RunStep(context.Background(), orchestrator.Step{Component: "baadbaan", Action: orchestrator.ActionBackup, Command: "baadbaan.snapshot-backup"})
	if !errors.Is(err, workflow.ErrExternalExecutionUncertain) || !r.externalExecutionUncertain {
		t.Fatalf("failed fence did not block automatic recovery: %v", err)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("snapshot executed with an unverified writer fence")
	}
	if err := r.RecoverFailure(context.Background()); err == nil {
		t.Fatal("unsafe compensation accepted")
	}
}

func TestEarlyValidationWritesSupportLog(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux support log fixture")
	}
	cfg := runtimeconfig.Default()
	state, err := os.MkdirTemp(".", ".early-log-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(state)
	cfg.StateDir, err = filepath.Abs(state)
	if err != nil {
		t.Fatal(err)
	}
	cfg.LogFile = filepath.Join(cfg.StateDir, "updatetoolbox.log")
	if _, err := (Service{}).RunStagingUpdate(context.Background(), cfg, "unused"); err == nil {
		t.Fatal("staging opt-in bypassed")
	}
	data, err := os.ReadFile(cfg.LogFile)
	if err != nil || !strings.Contains(string(data), "Update process failed before execution") {
		t.Fatalf("early rejection missing from log: %v", err)
	}
}
