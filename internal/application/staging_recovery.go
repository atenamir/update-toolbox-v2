package application

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"

	"github.com/atenamir/update-toolbox-v2/internal/orchestrator"
	"github.com/atenamir/update-toolbox-v2/internal/runtimeconfig"
	"github.com/atenamir/update-toolbox-v2/internal/selfupdate"
	"github.com/atenamir/update-toolbox-v2/internal/workflow"
)

const recoveryPlanLimit = 1 << 20

type recoveryPlan struct {
	MigrationApprovals map[string]runtimeconfig.MigrationApproval `json:"migration_approvals,omitempty"`
	StrictDeployment   bool                                       `json:"strict_deployment,omitempty"`
	OperationID        string                                     `json:"operation_id"`
	Versions           map[string]string                          `json:"version_files"`
	Sources            map[string]string                          `json:"source_versions"`
	Targets            map[string]string                          `json:"target_versions,omitempty"`
	Commands           map[string]workflow.Plan                   `json:"commands"`
	NativeBackupDir    string                                     `json:"native_backup_dir,omitempty"`
	NativeServices     map[string]runtimeconfig.ServiceInventory  `json:"native_services,omitempty"`
	Production         bool                                       `json:"production,omitempty"`
	InstallationRoots  map[string]string                          `json:"installation_roots,omitempty"`
	ProtectedPaths     map[string][]string                        `json:"protected_paths,omitempty"`
	SelfUpdate         *selfUpdateRecovery                        `json:"self_update,omitempty"`
}

type selfUpdateRecovery struct {
	Target  string             `json:"target"`
	Release selfupdate.Release `json:"release"`
}

// Write an atomic, durable private record before any service is mutated.
func writeRecoveryFile(dir, name string, data []byte) error {
	f, err := os.CreateTemp(dir, ".recovery-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, writeErr := f.Write(data)
	if writeErr == nil {
		writeErr = f.Sync()
	}
	if err := errors.Join(writeErr, f.Close()); err != nil {
		return err
	}
	if err := os.Rename(f.Name(), filepath.Join(dir, name)); err != nil {
		return err
	}
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	return errors.Join(d.Sync(), d.Close())
}

func (r *stagingRunner) saveRecoveryPlan(id string) error {
	p := recoveryPlan{OperationID: id, StrictDeployment: r.strictDeployment, Production: r.production,
		MigrationApprovals: r.migrationApprovals, Versions: r.operationVersions(), Sources: r.sources,
		Targets: r.targets, Commands: map[string]workflow.Plan{}, InstallationRoots: r.installationRoots,
		ProtectedPaths: r.protectedPaths}
	if r.selfUpdate != nil {
		p.SelfUpdate = &selfUpdateRecovery{Target: r.selfUpdate.target, Release: r.selfUpdate.release}
	}
	if r.nativeConfig != nil {
		p.NativeBackupDir = r.nativeConfig.DurableBackupDir
		p.NativeServices = map[string]runtimeconfig.ServiceInventory{}
		for component := range r.sources {
			if inventory, ok := r.nativeConfig.Services[component]; ok {
				p.NativeServices[component] = inventory
			}
		}
	}
	for component := range r.sources {
		suffixes := []string{"maintenance-enter", "internal-start", "rollback-health-check", "maintenance-exit", "rollback"}
		if r.nativeConfig != nil && (component == "baadbaan" || component == "technical") {
			suffixes = append(suffixes, "writer-fence-check")
			if _, ok := r.commands[component+".schema-reconcile"]; ok {
				suffixes = append(suffixes, "schema-reconcile")
			}
		}
		if r.strictDeployment && (r.nativeConfig == nil || (component != "baadbaan" && component != "technical")) {
			suffixes = append(suffixes, "writer-fence-check")
		}
		if _, ok := r.commands[component+".public-health-check"]; ok {
			suffixes = append(suffixes, "public-health-check")
		}
		for _, suffix := range suffixes {
			name := component + "." + suffix
			p.Commands[name] = r.commands[name]
		}
	}
	data, err := json.Marshal(p)
	if err != nil {
		return err
	}
	if len(data) > recoveryPlanLimit {
		return errors.New("recovery plan too large")
	}
	if err := writeRecoveryFile(r.workspace, "recovery-plan.json", data); err != nil {
		return err
	}
	digest := sha256.Sum256(data)
	return writeRecoveryFile(r.workspace, "recovery-plan.sha256", []byte(hex.EncodeToString(digest[:])+"\n"))
}

func readRecoveryPlan(root *os.Root, name string) (recoveryPlan, error) {
	var p recoveryPlan
	info, err := root.Lstat(name)
	if err != nil {
		return p, err
	}
	if !info.Mode().IsRegular() || info.Size() > recoveryPlanLimit || info.Mode().Perm()&0077 != 0 {
		return p, errors.New("invalid private recovery plan")
	}
	f, err := root.Open(name)
	if err != nil {
		return p, err
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil {
		return p, err
	}
	if !os.SameFile(info, opened) {
		return p, errors.New("recovery plan changed")
	}
	data, err := io.ReadAll(io.LimitReader(f, recoveryPlanLimit+1))
	if err != nil {
		return p, err
	}
	if len(data) > recoveryPlanLimit || int64(len(data)) != opened.Size() {
		return p, errors.New("recovery plan size changed")
	}
	checksumName := filepath.Join(filepath.Dir(name), "recovery-plan.sha256")
	checksumStat, err := root.Lstat(checksumName)
	if err != nil {
		return p, err
	}
	if !checksumStat.Mode().IsRegular() || checksumStat.Size() != 65 {
		return p, errors.New("invalid recovery checksum file")
	}
	checksum, err := root.Open(checksumName)
	if err != nil {
		return p, err
	}
	checksumInfo, err := checksum.Stat()
	if err != nil || !checksumInfo.Mode().IsRegular() || !os.SameFile(checksumStat, checksumInfo) || checksumInfo.Size() != 65 || checksumInfo.Mode().Perm()&0077 != 0 {
		_ = checksum.Close()
		return p, errors.New("invalid recovery plan checksum")
	}
	expected, err := io.ReadAll(io.LimitReader(checksum, 66))
	if err := errors.Join(err, checksum.Close()); err != nil {
		return p, err
	}
	digest := sha256.Sum256(data)
	if string(expected) != hex.EncodeToString(digest[:])+"\n" {
		return p, errors.New("recovery plan checksum mismatch")
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&p); err != nil {
		return recoveryPlan{}, err
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return recoveryPlan{}, errors.New("recovery plan contains trailing data")
	}
	return p, nil
}

// RecoverStagingOperation reconstructs compensation from a durable journal.
// A stale lock is deliberately not removed here: an operator must first
// establish that the old process and its external commands are stopped.
func RecoverStagingOperation(ctx context.Context, cfg runtimeconfig.Config, id string) (resultErr error) {
	return RecoverOperationWithCapability(ctx, cfg, id, nil)
}

func RecoverOperation(ctx context.Context, cfg runtimeconfig.Config, id string) (resultErr error) {
	return RecoverOperationWithCapability(ctx, cfg, id, nil)
}

func RecoverOperationWithCapability(ctx context.Context, cfg runtimeconfig.Config, id string, capability *SelfUpdateExecution) (resultErr error) {
	if ctx == nil || runtime.GOOS != "linux" || !cfg.ExecutionEnabled() {
		return errors.New("recovery requires an explicit Linux execution configuration")
	}
	if err := cfg.Validate(); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, cfg.RecoveryTimeout())
	defer cancel()
	journal, err := orchestrator.OpenJournal(cfg.StateDir)
	if err != nil {
		return err
	}
	lock, err := journal.Acquire()
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, lock.Release()) }()
	current, state, err := journal.Load()
	if err != nil {
		return err
	}
	if current != id || state.Status == orchestrator.ExecutionSucceeded {
		return errors.New("only the exact unresolved operation can be recovered")
	}
	p, workspace, err := findRecoveryWorkspace(cfg.StateDir, id)
	if err != nil {
		return err
	}
	log, err := openUpdateLog(cfg, nil)
	if err != nil {
		// Never block an authorized restore just because logging is unavailable.
		_, _ = fmt.Fprintln(os.Stderr, "WARNING: update log unavailable during recovery; using stderr")
		log = &updateLog{}
	}
	log.id = id
	log.event("WARN", "Offline recovery requested")
	r := stagingRunner{log: log, workspace: workspace, request: PreflightRequest{VersionFiles: p.Versions},
		sources: p.Sources, targets: p.Targets, commands: p.Commands, operationID: id, strictDeployment: p.StrictDeployment,
		production: p.Production, migrationApprovals: p.MigrationApprovals, installationRoots: p.InstallationRoots,
		protectedPaths: p.ProtectedPaths}
	if p.SelfUpdate != nil {
		if capability == nil || filepath.Clean(capability.Target) != p.SelfUpdate.Target || filepath.Dir(p.SelfUpdate.Target) != cfg.InstallationRoots["toolbox"] ||
			p.SelfUpdate.Release.From != p.Sources["toolbox"] || p.SelfUpdate.Release.To != p.Targets["toolbox"] {
			return errors.New("independent self-update recovery capability or inventory mismatch")
		}
		execution, err := NewSelfUpdateExecution(cfg, p.SelfUpdate.Target)
		if err != nil {
			return err
		}
		r.selfUpdate = &integratedSelfUpdate{target: execution.Target, versionFile: p.Versions["toolbox"], release: p.SelfUpdate.Release, supervisor: execution.Supervisor}
	}
	for component, approval := range p.MigrationApprovals {
		if !reflect.DeepEqual(approval, cfg.MigrationApprovals[component]) {
			return errors.New("migration approval changed since operation")
		}
	}
	if p.StrictDeployment != cfg.RequireDeploymentChecks {
		return errors.New("deployment acceptance mode changed since operation")
	}
	if p.Production != cfg.ProductionExecution {
		return errors.New("execution mode changed since operation")
	}
	if p.Production && (!reflect.DeepEqual(p.InstallationRoots, cfg.InstallationRoots) || !equalProtectedPaths(p.ProtectedPaths, cfg.ProtectedPaths)) {
		return errors.New("production filesystem inventory changed since operation")
	}
	if (p.NativeBackupDir != "") != cfg.NativeBackupsEnabled() {
		return errors.New("native backup mode changed since operation")
	}
	if p.NativeBackupDir != "" {
		if p.NativeBackupDir != cfg.DurableBackupDir {
			return errors.New("durable backup directory changed since operation")
		}
		for component := range p.Sources {
			if component != "baadbaan" && component != "technical" {
				continue
			}
			inventory, ok := p.NativeServices[component]
			if !ok || inventory != cfg.Services[component] {
				return fmt.Errorf("native recovery inventory changed for %q", component)
			}
		}
		r.nativeConfig = &cfg
	}
	for _, item := range state.Steps {
		if item.Status == orchestrator.StatusPending {
			break
		}
		step := item.Step
		c := step.Component
		if p.Versions[c] == "" || p.Versions[c] != cfg.VersionFiles[c] || p.Sources[c] == "" {
			return fmt.Errorf("recovery inventory changed for %q", c)
		}
		switch {
		case step.Command == "toolbox.self-update-finalize":
			r.selfUpdateCommitStarted = true
		case step.Command == c+".maintenance-exit":
			r.trafficReleaseStarted = true
		case step.Command == c+".maintenance-enter":
			r.entered = append(r.entered, c)
		case step.Command == c+".snapshot-backup" && item.Status == orchestrator.StatusSucceeded:
			r.backedUp = append(r.backedUp, c)
		case (step.Action == orchestrator.ActionApply && step.Command != c+".maintenance-exit") || step.Action == orchestrator.ActionDockerDown:
			r.mutationStarted = true
		}
	}
	if r.mutationStarted && len(r.backedUp) != len(r.entered) {
		return errors.New("incomplete coordinated snapshots; manual recovery required")
	}
	// The journal remains unresolved until independently inspected. Never
	// represent a failed update as successful merely because compensation ran.
	return r.RecoverFailure(ctx)
}

func equalProtectedPaths(left, right map[string][]string) bool {
	if len(left) != len(right) {
		return false
	}
	for component, paths := range left {
		other, ok := right[component]
		if !ok || !reflect.DeepEqual(paths, other) {
			return false
		}
	}
	return true
}

func findRecoveryWorkspace(stateDir, id string) (p recoveryPlan, workspace string, resultErr error) {
	root, err := os.OpenRoot(stateDir)
	if err != nil {
		return p, "", err
	}
	defer root.Close()
	entries, err := os.ReadDir(stateDir)
	if err != nil {
		return p, "", err
	}
	for _, entry := range entries {
		if !entry.IsDir() || !strings.HasPrefix(entry.Name(), "update-") {
			continue
		}
		// An incomplete, unrelated workspace (crash before BindOperation)
		// must not block recovery of an operation with a published journal.
		marker, err := readRecoveryMarker(root, filepath.Join(entry.Name(), "operation-id"))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return p, "", err
		}
		if marker != id+"\n" {
			continue
		}
		candidate, err := readRecoveryPlan(root, filepath.Join(entry.Name(), "recovery-plan.json"))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return p, "", err
		}
		if candidate.OperationID != id {
			return p, "", errors.New("recovery marker and plan identify different operations")
		}
		if candidate.OperationID == id {
			if workspace != "" {
				return p, "", errors.New("multiple recovery workspaces match the operation")
			}
			p = candidate
			workspace = filepath.Join(stateDir, entry.Name())
		}
	}
	if workspace == "" {
		return p, "", errors.New("durable recovery plan unavailable")
	}
	return p, workspace, nil
}

// ReconcileStagingOperation requires a completed compensation receipt plus
// an operator's independent health inspection. It preserves the failed
// execution in a distinct archive instead of rewriting history.
func ReconcileStagingOperation(cfg runtimeconfig.Config, id string) (resultErr error) {
	return ReconcileOperation(cfg, id)
}

func ReconcileOperation(cfg runtimeconfig.Config, id string) (resultErr error) {
	if runtime.GOOS != "linux" || !cfg.ExecutionEnabled() {
		return errors.New("reconciliation requires an explicit Linux execution configuration")
	}
	if err := cfg.Validate(); err != nil {
		return err
	}
	journal, err := orchestrator.OpenJournal(cfg.StateDir)
	if err != nil {
		return err
	}
	lock, err := journal.Acquire()
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, lock.Release()) }()
	current, state, err := journal.Load()
	if err != nil {
		return err
	}
	if current != id || state.Status == orchestrator.ExecutionSucceeded {
		return errors.New("only the exact unresolved operation can be reconciled")
	}
	_, workspace, err := findRecoveryWorkspace(cfg.StateDir, id)
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(workspace)
	if err != nil {
		return err
	}
	defer root.Close()
	receipt, err := readRecoveryMarker(root, "recovery-status.txt")
	if err != nil {
		return err
	}
	if receipt != "compensation completed; manual reconciliation required\n" {
		return errors.New("successful compensation receipt required")
	}
	return journal.ArchiveReconciled(lock, id)
}

func readRecoveryMarker(root *os.Root, name string) (string, error) {
	info, err := root.Lstat(name)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() || info.Size() < 1 || info.Size() > 129 || info.Mode().Perm()&0077 != 0 {
		return "", errors.New("invalid private recovery marker")
	}
	f, err := root.Open(name)
	if err != nil {
		return "", err
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil {
		return "", err
	}
	if !os.SameFile(info, opened) || opened.Size() != info.Size() || !opened.Mode().IsRegular() {
		return "", errors.New("recovery marker changed during open")
	}
	data, err := io.ReadAll(io.LimitReader(f, 130))
	if err != nil {
		return "", err
	}
	if int64(len(data)) != info.Size() {
		return "", errors.New("recovery marker size changed")
	}
	return string(data), nil
}
