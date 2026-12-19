package application

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/atenamir/update-toolbox-v2/internal/engine"
	"github.com/atenamir/update-toolbox-v2/internal/orchestrator"
	"github.com/atenamir/update-toolbox-v2/internal/patch"
	"github.com/atenamir/update-toolbox-v2/internal/runtimeconfig"
	"github.com/atenamir/update-toolbox-v2/internal/selfupdate"
	"github.com/atenamir/update-toolbox-v2/internal/updatelog"
	"github.com/atenamir/update-toolbox-v2/internal/version"
	"github.com/atenamir/update-toolbox-v2/internal/workflow"
)

type StagingUpdateResult struct {
	engine.Result
	Workspace string `json:"workspace,omitempty"`
}

// RunStagingUpdate preserves the isolated staging entry point for fixtures and
// acceptance rehearsals. Production callers must use RunUpdate with an
// explicitly validated production configuration.
func (s Service) RunStagingUpdate(ctx context.Context, cfg runtimeconfig.Config, bundlePath string) (out StagingUpdateResult, resultErr error) {
	if !cfg.StagingExecution || cfg.ProductionExecution {
		err := errors.New("staging execution requires explicit staging mode")
		s.logInitializationFailure(cfg, err)
		return StagingUpdateResult{}, err
	}
	return s.runUpdate(ctx, cfg, bundlePath)
}

// RunUpdate executes a signed update in either explicit staging or production
// mode. Config validation keeps those modes mutually exclusive and applies the
// stronger production admission requirements before artifact parsing.
func (s Service) RunUpdate(ctx context.Context, cfg runtimeconfig.Config, bundlePath string) (out StagingUpdateResult, resultErr error) {
	return s.runUpdate(ctx, cfg, bundlePath)
}

func (s Service) runUpdate(ctx context.Context, cfg runtimeconfig.Config, bundlePath string) (out StagingUpdateResult, resultErr error) {
	var zero StagingUpdateResult
	var log *updateLog
	defer func() {
		if resultErr != nil && log == nil {
			s.logInitializationFailure(cfg, resultErr)
		}
	}()
	if ctx == nil || runtime.GOOS != "linux" || !cfg.ExecutionEnabled() {
		return zero, errors.New("update execution requires Linux and an explicit execution mode")
	}
	if err := cfg.Validate(); err != nil {
		return zero, err
	}
	if cfg.BundlePublicKey == "" && !cfg.AllowUnsignedLab {
		return zero, errors.New("signed update required; unsigned execution is isolated lab only")
	}
	ctx, cancel := context.WithTimeout(ctx, cfg.UpdateTimeout())
	defer cancel()
	if err := selfupdate.CheckRunningBinary(); err != nil {
		return zero, err
	}
	if err := runtimeconfig.Compatible(cfg.Target, runtimeconfig.DetectHost()); err != nil {
		return zero, err
	}
	journal, err := orchestrator.OpenJournal(cfg.StateDir)
	if err != nil {
		return zero, err
	}
	log, err = openUpdateLog(cfg, s.Log)
	if err != nil {
		return zero, err
	}
	started := time.Now()
	phase := "Update initialization"
	if err := log.begin(); err != nil {
		log = nil
		return zero, err
	}
	log.event("INFO", "Update requested")
	log.event("INFO", updatelog.Bar(0))
	defer func() {
		if out.OperationID != "" {
			log.id = out.OperationID
		}
		elapsed := time.Since(started).Round(time.Millisecond)
		if resultErr != nil {
			log.event("ERROR", safeUpdateReason(resultErr, phase))
			log.event("ERROR", fmt.Sprintf("Update process failed (%s)", elapsed))
		} else {
			log.event("INFO", updatelog.Bar(100))
			log.event("SUCCESS", fmt.Sprintf("Update process succeeded (%s)", elapsed))
		}
	}()
	dir, err := os.MkdirTemp(cfg.StateDir, "update-")
	if err != nil {
		return zero, err
	}
	retain := false
	defer func() {
		if !retain {
			_ = os.RemoveAll(dir)
		}
	}()
	// Reserve an operator-selected floor on every involved local volume.
	// Individual copy and restore size checks remain mandatory.
	phase = "Disk capacity admission"
	if cfg.MinFreeSpaceMiB > 0 {
		paths := []string{cfg.StateDir, os.TempDir()}
		if cfg.NativeBackupsEnabled() {
			paths = append(paths, cfg.DurableBackupDir)
		}
		for _, p := range paths {
			if err := runtimeconfig.CheckCopySpace(p, uint64(cfg.MinFreeSpaceMiB)<<20); err != nil {
				return zero, err
			}
		}
	}
	phase = "Patch capture"
	log.event("INFO", "Capturing patch ...")
	snapshot, _, err := patch.CaptureBundleSnapshotInContext(ctx, dir, bundlePath)
	if err != nil {
		return zero, err
	}
	phase = "Patch authentication"
	log.event("INFO", "Verifying patch authenticity ...")
	snapshot, digest, err := authenticateCapturedBundle(ctx, cfg, bundlePath, snapshot)
	if err != nil {
		return zero, err
	}
	phase = "Patch extraction"
	log.event("INFO", "Patch extracting ...")
	artifactDir := filepath.Join(dir, "artifact")
	manifest, err := patch.ExtractVerifiedMultiComponentPackageContext(ctx, snapshot, artifactDir, cfg.ProtectedPaths)
	if err != nil {
		return zero, err
	}
	log.event("INFO", "Patch extracted")
	phase = "Preflight"
	request := PreflightRequest{BundlePath: snapshot, VersionFiles: map[string]string{}}
	for _, part := range manifest.Components {
		if cfg.BundlePublicKey != "" {
			inner, err := patch.ReadVerifiedPatchManifestContext(ctx, filepath.Join(artifactDir, filepath.FromSlash(part.Archive)))
			if err != nil {
				return zero, err
			}
			if inner.FormatVersion != 2 {
				return zero, fmt.Errorf("signed execution requires source-bound format 2 for %q", part.Name)
			}
		}
		request.VersionFiles[part.Name] = cfg.VersionFiles[part.Name]
	}
	preflight, err := s.preflightSnapshot(ctx, request, cfg.ProtectedPaths)
	if err != nil {
		return zero, err
	}
	if preflight.ArtifactSHA256 != digest {
		return zero, errors.New("authenticated snapshot identity changed")
	}
	log.event("INFO", fmt.Sprintf("Version: %s -> %s", manifest.FromVersion, manifest.ToVersion))
	log.event("INFO", "Preflight passed")
	phase = "Update plan validation"
	changed := make(map[string]patch.BundleComponent, len(manifest.Components))
	for _, part := range manifest.Components {
		changed[part.Name] = part
	}
	var toolboxUpdate *integratedSelfUpdate
	if part, ok := changed["toolbox"]; ok && cfg.ProductionExecution {
		toolboxUpdate, err = prepareIntegratedSelfUpdate(ctx, cfg, manifest, artifactDir, part, s.SelfUpdate)
		if err != nil {
			return zero, err
		}
	} else if manifest.SelfUpdate != nil {
		return zero, errors.New("self-update artifacts are accepted only for a production Toolbox transition")
	}
	affected, err := cfg.Affected(preflight.Components)
	if err != nil {
		return zero, err
	}
	// Preserve existing lab configurations without public probes. Once a
	// deployment configures one, require every affected component's public
	// probe before any update can begin.
	publicProbes := 0
	for _, component := range affected {
		if _, ok := cfg.Commands[component+".public-health-check"]; ok {
			publicProbes++
		}
	}
	if cfg.RequireDeploymentChecks && publicProbes != len(affected) {
		return zero, errors.New("deployment acceptance requires public health checks for every affected component")
	}
	if publicProbes != 0 && publicProbes != len(affected) {
		return zero, errors.New("public health checks must cover all affected components")
	}
	runner := &stagingRunner{
		service: s, log: log, request: request, digest: preflight.ArtifactSHA256,
		commands: map[string]workflow.Plan{}, targets: map[string]string{}, sources: map[string]string{},
		workspace: dir, protectedPaths: cfg.ProtectedPaths,
		archives: map[string]componentArchiveIdentity{}, versionFiles: map[string]string{},
		installationRoots: cfg.InstallationRoots, strictDeployment: cfg.RequireDeploymentChecks,
		migrationApprovals: map[string]runtimeconfig.MigrationApproval{},
		production:         cfg.ProductionExecution,
		selfUpdate:         toolboxUpdate,
	}
	if cfg.NativeBackupsEnabled() {
		runner.nativeConfig = &cfg
	}
	plan := orchestrator.ExecutionPlan{FromVersion: manifest.FromVersion, ToVersion: manifest.ToVersion}
	add := func(component string, action orchestrator.Action, name string) {
		plan.Steps = append(plan.Steps, orchestrator.Step{Number: len(plan.Steps) + 1, Component: component, Action: action, Command: name})
	}
	add(manifest.Components[0].Name, orchestrator.ActionPreflight, "locked-preflight")
	for _, component := range affected {
		part, willChange := changed[component]
		if cfg.RequireDeploymentChecks {
			if willChange && cfg.InstallationRoots[component] == "" {
				return zero, fmt.Errorf("installation root required for %q", component)
			}
			if (component == "baadbaan" || component == "technical") && !cfg.NativeBackupsEnabled() {
				return zero, errors.New("deployment acceptance requires native SQL and storage backup")
			}
		}
		backupMode := "adapter"
		if cfg.NativeBackupsEnabled() && (component == "baadbaan" || component == "technical") {
			if _, ok := cfg.Services[component]; !ok {
				return zero, fmt.Errorf("native service backup requires approved inventory for %q", component)
			}
			backupMode = "native"
		}
		versionPath := cfg.VersionFiles[component]
		if versionPath == "" {
			return zero, fmt.Errorf("affected component %q requires configured version file", component)
		}
		if cfg.ProductionExecution && versionPath != filepath.Join(cfg.InstallationRoots[component], "version.txt") {
			return zero, fmt.Errorf("production component %q requires version.txt inside its approved installation root", component)
		}
		runner.versionFiles[component] = versionPath
		archivePath := ""
		if willChange {
			runner.targets[component] = part.ToVersion
			runner.sources[component] = part.FromVersion
			archivePath = filepath.Join(artifactDir, filepath.FromSlash(part.Archive))
			runner.archives[component] = componentArchiveIdentity{path: archivePath, digest: part.SHA256}
		} else {
			installed, err := (version.FileSource{Path: versionPath}).Detect(ctx)
			if err != nil {
				return zero, fmt.Errorf("affected component %q: %w", component, err)
			}
			runner.sources[component] = installed.String()
			runner.targets[component] = installed.String()
		}
		if cfg.RequireDeploymentChecks {
			if approval, ok := cfg.MigrationApprovals[component]; ok && willChange {
				if approval.FromVersion != runner.sources[component] || approval.ToVersion != runner.targets[component] {
					return zero, fmt.Errorf("migration approval release pair mismatch for %q", component)
				}
				if err := validateApprovedMigrationObjects(approval.Objects); err != nil {
					return zero, err
				}
				runner.migrationApprovals[component] = approval
			}
			if _, hook := cfg.Commands[component+".schema-reconcile"]; hook && willChange && runner.migrationApprovals[component].FromVersion == "" {
				return zero, fmt.Errorf("schema reconciliation requires exact migration object approval for %q", component)
			}
		}
		componentDir := filepath.Join(dir, component)
		if err := os.Mkdir(componentDir, 0700); err != nil {
			return zero, err
		}
		var names []string
		if willChange {
			if !orchestrator.CheckV1Coverage(component, cfg.Workflows[component]).Complete {
				return zero, fmt.Errorf("incomplete V1 command sequence for %q", component)
			}
			names = append(names, cfg.Workflows[component]...)
		}
		for _, suffix := range []string{"maintenance-enter", "snapshot-backup", "internal-start", "health-check", "maintenance-exit", "rollback", "rollback-health-check"} {
			names = append(names, component+"."+suffix)
		}
		if backupMode == "native" || cfg.RequireDeploymentChecks {
			names = append(names, component+".writer-fence-check")
			if _, ok := cfg.Commands[component+".schema-reconcile"]; ok {
				names = append(names, component+".schema-reconcile")
			}
		}
		if publicProbes != 0 {
			names = append(names, component+".public-health-check")
		}
		if willChange && component == "docker" {
			names = append(names, "docker.docker-down-after-component-updates")
		}
		local := cfg
		local.Workflows = map[string][]string{component: names}
		commands, err := workflow.BuildPlan(local, component)
		if err != nil {
			return zero, err
		}
		values := map[string]string{
			"{bundle_snapshot}":     snapshot,
			"{component_archive}":   archivePath,
			"{operation_dir}":       componentDir,
			"{update_dir}":          dir,
			"{version_file}":        versionPath,
			"{from_version}":        runner.sources[component],
			"{to_version}":          runner.targets[component],
			"{service_backup_mode}": backupMode,
		}
		for _, command := range commands.Steps {
			if command.Name == component+".public-health-check" {
				// The same probe runs after normal release, compensation and
				// offline forward reconciliation. Do not bind it to a target
				// version or temporary workspace; version is checked separately.
				for _, arg := range command.Args {
					if strings.ContainsAny(arg, "{}") {
						return zero, fmt.Errorf("public health probe %q must use literal arguments", command.Name)
					}
				}
			}
			if backupMode == "native" && (command.Name == component+".snapshot-backup" || command.Name == component+".rollback") {
				if !hasStageArg(command.Args, "{service_backup_mode}") || (command.Name == component+".rollback" && !hasStageArg(command.Args, "{verified_storage}")) {
					return zero, fmt.Errorf("native backup adapter placeholders missing for %q", command.Name)
				}
			}
			for i, arg := range command.Args {
				if value, ok := values[arg]; ok {
					command.Args[i] = value
				}
			}
			runner.commands[command.Name] = workflow.Plan{Component: component, Steps: []workflow.Step{command}}
		}
		add(component, orchestrator.ActionBackup, component+".maintenance-enter")
	}
	// Quiesce all affected services before taking any coordinated snapshot.
	for _, component := range affected {
		add(component, orchestrator.ActionBackup, component+".snapshot-backup")
	}
	for _, step := range preflight.V1StagePlan.Steps {
		if step.Action == orchestrator.ActionPreflight || step.Action == orchestrator.ActionVerify {
			continue
		}
		add(step.Component, step.Action, step.Component+"."+step.Command)
	}
	// Internal readiness is separate from releasing public traffic. Keep
	// the write fence in place until every affected component is healthy.
	for _, component := range affected {
		// Integrated activation already starts and independently verifies the
		// new managed Toolbox service. Starting it a second time can create a
		// duplicate supervisor process or make service state ambiguous.
		if component == "toolbox" && toolboxUpdate != nil {
			continue
		}
		add(component, orchestrator.ActionApply, component+".internal-start")
	}
	for _, component := range affected {
		add(component, orchestrator.ActionVerify, component+".health-check")
	}
	add(manifest.Components[0].Name, orchestrator.ActionVerify, "verified-before-release")
	if toolboxUpdate != nil {
		add("toolbox", orchestrator.ActionVerify, "toolbox.self-update-finalize")
	}
	for _, component := range affected {
		add(component, orchestrator.ActionApply, component+".maintenance-exit")
	}
	if publicProbes != 0 {
		for _, component := range affected {
			add(component, orchestrator.ActionVerify, component+".public-health-check")
		}
	}
	phase = "Update execution"
	log.event("INFO", "Update started ...")
	result, err := engine.ExecuteVerifiedPlanWithOptions(ctx, journal, plan, runner, engine.Options{RecoveryTimeout: cfg.RecoveryTimeout(), OperationID: s.OperationID, BeforeStart: func() error { return CheckUnresolvedOrganization(cfg) }})
	retain = result.OperationID != ""
	if !retain {
		return StagingUpdateResult{Result: result}, err
	}
	return StagingUpdateResult{Result: result, Workspace: dir}, err
}

// logInitializationFailure records admission failures that happen before the
// regular operation log is opened. Invalid paths are never trusted; stderr is
// the safe fallback for malformed or non-Linux configurations.
func (s Service) logInitializationFailure(cfg runtimeconfig.Config, err error) {
	var log *updateLog
	if cfg.Validate() == nil && runtime.GOOS == "linux" && cfg.StateDir != "" {
		log, _ = openUpdateLog(cfg, s.Log)
	}
	if log == nil {
		log = &updateLog{display: s.Log}
	}
	log.event("ERROR", safeUpdateReason(err, "Update initialization"))
	log.event("ERROR", "Update process failed before execution")
}

type componentArchiveIdentity struct {
	path   string
	digest string
}

type stagingRunner struct {
	log                        *updateLog
	service                    Service
	request                    PreflightRequest
	versionFiles               map[string]string
	operationID                string
	nativeConfig               *runtimeconfig.Config
	digest                     string
	commands                   map[string]workflow.Plan
	targets                    map[string]string
	sources                    map[string]string
	workspace                  string
	entered                    []string
	backedUp                   []string
	mutationStarted            bool
	trafficReleaseStarted      bool
	externalExecutionUncertain bool
	protectedPaths             map[string][]string
	archives                   map[string]componentArchiveIdentity
	installationRoots          map[string]string
	strictDeployment           bool
	production                 bool
	migrationApprovals         map[string]runtimeconfig.MigrationApproval
	selfUpdate                 *integratedSelfUpdate
	selfUpdateCommitStarted    bool
}

func (r *stagingRunner) ObserveProgress(result engine.Result) {
	r.log.progress(result)
	if r.service.Progress != nil {
		r.service.Progress(result)
	}
}

func (r *stagingRunner) BindOperation(id string) error {
	r.operationID = id
	if err := r.saveRecoveryPlan(id); err != nil {
		return err
	}
	file, err := os.OpenFile(filepath.Join(r.workspace, "operation-id"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, writeErr := file.WriteString(id + "\n")
	if writeErr == nil {
		writeErr = file.Sync()
	}
	if err := errors.Join(writeErr, file.Close()); err != nil {
		return err
	}
	dir, err := os.Open(r.workspace)
	if err != nil {
		return err
	}
	return errors.Join(dir.Sync(), dir.Close())
}

func (r *stagingRunner) RunStep(ctx context.Context, step orchestrator.Step) error {
	if step.Action == orchestrator.ActionPreflight {
		if err := selfupdate.CheckRunningBinary(); err != nil {
			return err
		}
		current, err := r.service.preflightSnapshot(ctx, r.request, r.protectedPaths)
		if err != nil {
			return err
		}
		if current.ArtifactSHA256 != r.digest {
			return errors.New("artifact identity changed under operation lock")
		}
		for component, source := range r.sources {
			if err := r.checkVersion(ctx, component, source); err != nil {
				return err
			}
			if err := r.verifyHostFiles(ctx, component, false); err != nil {
				return err
			}
		}
		return nil
	}
	component := step.Component
	if step.Command == "verified-before-release" {
		if r.strictDeployment {
			for _, c := range r.entered {
				if err := r.checkNativeWriterFence(ctx, c); err != nil {
					r.externalExecutionUncertain = true
					return err
				}
			}
		}
		return nil
	}
	if step.Command == component+".maintenance-exit" {
		r.trafficReleaseStarted = true
	}
	if step.Command == component+".maintenance-enter" {
		r.entered = append(r.entered, component)
	}
	if r.strictDeployment && (step.Command == component+".snapshot-backup" || step.Command == component+".files-apply" || (!r.mutationStarted && step.Action == orchestrator.ActionApply && step.Command != component+".maintenance-exit")) {
		for _, c := range r.entered {
			if err := r.checkNativeWriterFence(ctx, c); err != nil {
				r.externalExecutionUncertain = true
				return err
			}
		}
	}
	if (step.Action == orchestrator.ActionApply && step.Command != component+".maintenance-exit") || step.Action == orchestrator.ActionDockerDown {
		if !r.mutationStarted {
			if err := r.verifyCoordinatedNativeSnapshots(ctx); err != nil {
				if errors.Is(err, workflow.ErrExternalExecutionUncertain) {
					r.externalExecutionUncertain = true
				}
				return err
			}
		}
		r.mutationStarted = true
	}
	if step.Command == component+".files-apply" {
		identity, ok := r.archives[component]
		if !ok {
			return errors.New("missing extracted component identity")
		}
		digest, err := patch.HashBundleSnapshot(ctx, identity.path)
		if err != nil || digest != identity.digest {
			return fmt.Errorf("extracted component archive changed: %q", component)
		}
		if err := r.verifyHostFiles(ctx, component, false); err != nil {
			return err
		}
	}
	if err := r.run(ctx, step.Command); err != nil {
		if errors.Is(err, workflow.ErrExternalExecutionUncertain) {
			r.externalExecutionUncertain = true
		}
		return err
	}
	if step.Command == component+".files-apply" {
		if err := r.verifyHostFiles(ctx, component, true); err != nil {
			return err
		}
	}
	if step.Command == component+".snapshot-backup" {
		if r.production && r.componentChanged(component) && !(component == "toolbox" && r.selfUpdate != nil) {
			identity, ok := r.archives[component]
			if !ok {
				return errors.New("production component archive unavailable for code backup")
			}
			manifest, err := patch.ReadVerifiedPatchManifestContext(ctx, identity.path)
			if err != nil {
				return err
			}
			if _, err := patch.CreateDurableBackupAt(manifest, r.installationRoots[component], r.codeBackupPath(component)); err != nil {
				return fmt.Errorf("create operation-bound code backup for %q: %w", component, err)
			}
		}
		r.backedUp = append(r.backedUp, component)
	}
	if step.Action == orchestrator.ActionVerify {
		return r.checkVersion(ctx, component, r.targets[component])
	}
	return nil
}

func (r *stagingRunner) verifyHostFiles(ctx context.Context, component string, target bool) error {
	if component == "toolbox" && r.selfUpdate != nil {
		return nil
	}
	identity, ok := r.archives[component]
	if !ok {
		return nil
	}
	root := r.installationRoots[component]
	if root == "" {
		if r.strictDeployment {
			return errors.New("installation root unavailable")
		}
		return nil
	}
	return patch.VerifyInstallationTransition(ctx, identity.path, identity.digest, root, r.protectedPaths[component], target)
}

func (r *stagingRunner) checkVersion(ctx context.Context, component, target string) error {
	actual, err := (version.FileSource{Path: r.operationVersions()[component]}).Detect(ctx)
	if err != nil {
		return err
	}
	expected, err := version.Parse(target, version.SchemeAuto)
	if err != nil || !version.Equivalent(actual, expected) {
		return fmt.Errorf("installed version mismatch for %q", component)
	}
	if component == "toolbox" && r.selfUpdate != nil {
		if err := selfupdate.VerifyInstalled(ctx, r.selfUpdate.target, target); err != nil {
			return fmt.Errorf("installed Toolbox binary mismatch: %w", err)
		}
	}
	return nil
}

func (r *stagingRunner) run(ctx context.Context, name string) (resultErr error) {
	started := time.Now()
	defer func() {
		elapsed := time.Since(started).Round(time.Millisecond)
		if resultErr != nil {
			r.log.event("ERROR", fmt.Sprintf("%s — %s (%s)", stageLabel(name), safeUpdateReason(resultErr, "Stage"), elapsed))
		} else {
			r.log.event("INFO", fmt.Sprintf("%s completed (%s)", stageLabel(name), elapsed))
		}
	}()
	if r.log != nil {
		ctx = workflow.WithCommandObserver(ctx, func(report workflow.CommandReport) {
			r.log.event("INFO", fmt.Sprintf("Command %s: exit=%d, stdout=%d bytes, stderr=%d bytes, %s (%s)", report.Name, report.ExitCode, report.StdoutBytes, report.StderrBytes, report.Diagnostic, report.Duration.Round(time.Millisecond)))
		})
	}
	if name == "toolbox.self-update-finalize" && r.selfUpdate != nil {
		r.selfUpdateCommitStarted = true
		return selfupdate.Finalize(ctx, r.selfUpdate.target)
	}
	plan, ok := r.commands[name]
	if !ok {
		return fmt.Errorf("unconfigured stage %q", name)
	}
	if r.production {
		component := plan.Component
		switch name {
		case component + ".git-backup":
			if component == "toolbox" && r.selfUpdate != nil {
				return selfupdate.CheckPending(r.selfUpdate.target)
			}
			return patch.VerifyBackupIntegrity(r.codeBackupPath(component))
		case component + ".files-apply":
			if component == "toolbox" && r.selfUpdate != nil {
				_, err := selfupdate.ActivatePendingWithVersion(ctx, r.selfUpdate.target, r.selfUpdate.candidate, r.selfUpdate.versionFile, r.sources[component], r.nativeConfig.BundlePublicKey, r.selfUpdate.release, r.selfUpdate.signature, r.selfUpdate.supervisor)
				return err
			}
			identity, ok := r.archives[component]
			if !ok {
				return errors.New("production component archive unavailable")
			}
			return patch.ApplyPatchInPlaceWithBackup(ctx, identity.path, r.installationRoots[component], r.codeBackupPath(component), r.protectedPaths[component])
		case component + ".rollback":
			if component == "toolbox" && r.selfUpdate != nil {
				return selfupdate.RollbackActivated(ctx, r.selfUpdate.target, r.sources[component], r.selfUpdate.supervisor)
			}
		}
	}
	return r.runConfiguredStage(ctx, name, plan)
}

func (r *stagingRunner) codeBackupPath(component string) string {
	return filepath.Join(r.workspace, component, "code-backup")
}

func (r *stagingRunner) componentChanged(component string) bool {
	return r.sources[component] != "" && r.targets[component] != "" && r.sources[component] != r.targets[component]
}

// Recovery is compensating execution, not a new update or a downgrade request.
// The failed operation remains blocked for operator reconciliation.
func (r *stagingRunner) RecoverFailure(ctx context.Context) (resultErr error) {
	r.log.event("WARN", "Recovery / rollback evaluation started")
	started := time.Now()
	defer func() {
		if resultErr != nil {
			r.log.event("ERROR", "Recovery incomplete or blocked; manual reconciliation required")
		} else {
			r.log.event("INFO", fmt.Sprintf("Recovery completed (%s); original update remains failed", time.Since(started).Round(time.Millisecond)))
		}
	}()
	if r.externalExecutionUncertain {
		return errors.Join(errors.New("external termination unverified; offline operator recovery required"), writeRecoveryFile(r.workspace, "recovery-status.txt", []byte("external termination unverified; offline operator recovery required\n")))
	}
	if r.selfUpdateCommitStarted {
		return errors.Join(errors.New("Toolbox self-update commit started; forward reconciliation required, automatic rollback forbidden"),
			writeRecoveryFile(r.workspace, "recovery-status.txt", []byte("Toolbox self-update commit started; forward reconciliation required\n")))
	}
	// Once any ingress might have reopened, restoring a database snapshot
	// could erase new customer writes. Refuse destructive compensation.
	if r.trafficReleaseStarted {
		return errors.Join(errors.New("traffic release attempted; forward reconciliation required, automatic rollback forbidden"),
			writeRecoveryFile(r.workspace, "recovery-status.txt", []byte("traffic release attempted; manual reconciliation required\n")))
	}
	if _, err := os.Lstat(filepath.Join(r.workspace, "recovery-traffic-release")); !errors.Is(err, os.ErrNotExist) {
		return errors.New("recovery traffic release already attempted or marker unavailable; automatic rollback forbidden")
	}
	if err := writeRecoveryFile(r.workspace, "recovery-status.txt", []byte("compensation in progress\n")); err != nil {
		return err
	}
	var recoveryErr error
	// Do not restore a snapshot when no application mutation was attempted.
	// Once mutation begins, stop all changed services before restoring any of
	// them, so cross-service traffic cannot corrupt a partially restored state.
	if r.mutationStarted {
		for _, component := range r.entered {
			if err := r.run(ctx, component+".maintenance-enter"); err != nil {
				recoveryErr = errors.Join(recoveryErr, err)
			}
		}
		if recoveryErr == nil && r.strictDeployment {
			for _, c := range r.entered {
				if err := r.checkNativeWriterFence(ctx, c); err != nil {
					recoveryErr = errors.Join(recoveryErr, err)
					break
				}
			}
		}
		if recoveryErr == nil {
			recoveryErr = r.verifyCoordinatedNativeSnapshots(ctx)
		}
		if recoveryErr == nil {
			for i := len(r.backedUp) - 1; i >= 0; i-- {
				component := r.backedUp[i]
				if err := r.run(ctx, component+".rollback"); err != nil {
					// A partial restore may leave external writers or the
					// dependency graph inconsistent. Keep every service fenced.
					recoveryErr = errors.Join(recoveryErr, err)
					break
				}
				if err := r.checkVersion(ctx, component, r.sources[component]); err != nil {
					recoveryErr = errors.Join(recoveryErr, err)
					break
				}
			}
		}
	}
	if recoveryErr == nil {
		for _, component := range r.entered {
			if component == "toolbox" && r.selfUpdate != nil && r.componentChanged(component) {
				continue
			}
			if err := r.run(ctx, component+".internal-start"); err != nil {
				recoveryErr = errors.Join(recoveryErr, err)
			}
		}
	}
	if recoveryErr == nil {
		for _, component := range r.entered {
			if err := r.run(ctx, component+".rollback-health-check"); err != nil {
				recoveryErr = errors.Join(recoveryErr, err)
			}
			if err := r.checkVersion(ctx, component, r.sources[component]); err != nil {
				recoveryErr = errors.Join(recoveryErr, err)
			}
		}
	}
	if recoveryErr == nil && len(r.entered) != 0 {
		// Record release intent durably before any external traffic can
		// resume. A crash here must never trigger a second SQL restore.
		recoveryErr = writeRecoveryFile(r.workspace, "recovery-traffic-release", []byte("started\n"))
		if recoveryErr == nil {
			for i := len(r.entered) - 1; i >= 0; i-- {
				if err := r.run(ctx, r.entered[i]+".maintenance-exit"); err != nil {
					recoveryErr = errors.Join(recoveryErr, err)
					break
				}
			}
		}
	}
	if recoveryErr == nil {
		for _, component := range r.entered {
			name := component + ".public-health-check"
			if _, configured := r.commands[name]; !configured {
				continue
			}
			if err := r.run(ctx, name); err != nil {
				recoveryErr = errors.Join(recoveryErr, err)
				break
			}
			if err := r.checkVersion(ctx, component, r.sources[component]); err != nil {
				recoveryErr = errors.Join(recoveryErr, err)
				break
			}
		}
	}
	status := "compensation completed; manual reconciliation required\n"
	if recoveryErr != nil {
		status = "compensation failed; manual reconciliation required\n"
	}
	if err := writeRecoveryFile(r.workspace, "recovery-status.txt", []byte(status)); err != nil {
		recoveryErr = errors.Join(recoveryErr, err)
	}
	return recoveryErr
}

func (r *stagingRunner) operationVersions() map[string]string {
	if r.versionFiles != nil {
		return r.versionFiles
	}
	return r.request.VersionFiles
}

func hasStageArg(args []string, want string) bool {
	for _, arg := range args {
		if arg == want {
			return true
		}
	}
	return false
}
