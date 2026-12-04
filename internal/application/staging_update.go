package application

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"

	"github.com/atenamir/update-toolbox-v2/internal/engine"
	"github.com/atenamir/update-toolbox-v2/internal/orchestrator"
	"github.com/atenamir/update-toolbox-v2/internal/patch"
	"github.com/atenamir/update-toolbox-v2/internal/runtimeconfig"
	"github.com/atenamir/update-toolbox-v2/internal/version"
	"github.com/atenamir/update-toolbox-v2/internal/workflow"
)

type StagingUpdateResult struct {
	engine.Result
	Workspace string `json:"workspace,omitempty"`
}

// RunStagingUpdate runs all changed components through trusted JSON adapters.
// It is deliberately opt-in and staging-only until real deployment adapters,
// crash reconciliation and database/filesystem rollback are acceptance-tested.
func (s Service) RunStagingUpdate(ctx context.Context, cfg runtimeconfig.Config, bundlePath string) (StagingUpdateResult, error) {
	var zero StagingUpdateResult
	if ctx == nil || runtime.GOOS != "linux" || !cfg.StagingExecution {
		return zero, errors.New("staging execution requires Linux and explicit operator opt-in")
	}
	if err := cfg.Validate(); err != nil {
		return zero, err
	}
	if err := runtimeconfig.Compatible(cfg.Target, runtimeconfig.DetectHost()); err != nil {
		return zero, err
	}
	journal, err := orchestrator.OpenJournal(cfg.StateDir)
	if err != nil {
		return zero, err
	}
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
	snapshot, _, err := patch.CaptureBundleSnapshotIn(dir, bundlePath)
	if err != nil {
		return zero, err
	}
	digest, err := authenticateBundleSnapshot(ctx, cfg, bundlePath, snapshot)
	if err != nil {
		return zero, err
	}
	artifactDir := filepath.Join(dir, "artifact")
	manifest, err := patch.ExtractVerifiedMultiComponentPackageWithPolicy(snapshot, artifactDir, cfg.ProtectedPaths)
	if err != nil {
		return zero, err
	}
	request := PreflightRequest{BundlePath: snapshot, VersionFiles: map[string]string{}}
	for _, part := range manifest.Components {
		if cfg.RequireBundleSignature {
			inner, err := patch.ReadVerifiedPatchManifest(filepath.Join(artifactDir, filepath.FromSlash(part.Archive)))
			if err != nil {
				return zero, err
			}
			if inner.FormatVersion != 2 {
				return zero, fmt.Errorf("signed execution requires source-bound format 2 for %q", part.Name)
			}
		}
		request.VersionFiles[part.Name] = cfg.VersionFiles[part.Name]
	}
	preflight, err := s.preflight(ctx, request, cfg.ProtectedPaths)
	if err != nil {
		return zero, err
	}
	if preflight.ArtifactSHA256 != digest {
		return zero, errors.New("authenticated snapshot identity changed")
	}
	runner := &stagingRunner{
		service: s, request: request, digest: preflight.ArtifactSHA256,
		commands: map[string]workflow.Plan{}, targets: map[string]string{}, sources: map[string]string{},
		workspace: dir, protectedPaths: cfg.ProtectedPaths,
		archives: map[string]componentArchiveIdentity{},
	}
	plan := orchestrator.ExecutionPlan{FromVersion: manifest.FromVersion, ToVersion: manifest.ToVersion}
	add := func(component string, action orchestrator.Action, name string) {
		plan.Steps = append(plan.Steps, orchestrator.Step{Number: len(plan.Steps) + 1, Component: component, Action: action, Command: name})
	}
	add(manifest.Components[0].Name, orchestrator.ActionPreflight, "locked-preflight")
	for _, part := range manifest.Components {
		component := part.Name
		runner.targets[component] = part.ToVersion
		runner.sources[component] = part.FromVersion
		runner.archives[component] = componentArchiveIdentity{path: filepath.Join(artifactDir, filepath.FromSlash(part.Archive)), digest: part.SHA256}
		componentDir := filepath.Join(dir, component)
		if err := os.Mkdir(componentDir, 0700); err != nil {
			return zero, err
		}
		if !orchestrator.CheckV1Coverage(component, cfg.Workflows[component]).Complete {
			return zero, fmt.Errorf("incomplete V1 command sequence for %q", component)
		}
		names := append([]string(nil), cfg.Workflows[component]...)
		for _, suffix := range []string{"maintenance-enter", "snapshot-backup", "internal-start", "health-check", "maintenance-exit", "rollback", "rollback-health-check"} {
			names = append(names, component+"."+suffix)
		}
		if component == "docker" {
			names = append(names, "docker.docker-down-after-component-updates")
		}
		local := cfg
		local.Workflows = map[string][]string{component: names}
		commands, err := workflow.BuildPlan(local, component)
		if err != nil {
			return zero, err
		}
		values := map[string]string{
			"{bundle_snapshot}":   snapshot,
			"{component_archive}": filepath.Join(artifactDir, filepath.FromSlash(part.Archive)),
			"{operation_dir}":     componentDir,
			"{update_dir}":        dir,
			"{version_file}":      request.VersionFiles[component],
			"{from_version}":      part.FromVersion,
			"{to_version}":        part.ToVersion,
		}
		for _, command := range commands.Steps {
			for i, arg := range command.Args {
				if value, ok := values[arg]; ok {
					command.Args[i] = value
				}
			}
			runner.commands[command.Name] = workflow.Plan{Component: component, Steps: []workflow.Step{command}}
		}
		add(component, orchestrator.ActionBackup, component+".maintenance-enter")
	}
	// Quiesce every changed component before taking any coordinated snapshot.
	for _, part := range manifest.Components {
		add(part.Name, orchestrator.ActionBackup, part.Name+".snapshot-backup")
	}
	for _, step := range preflight.V1StagePlan.Steps {
		if step.Action == orchestrator.ActionPreflight || step.Action == orchestrator.ActionVerify {
			continue
		}
		add(step.Component, step.Action, step.Component+"."+step.Command)
	}
	// Internal readiness is separate from releasing public traffic. Keep
	// the write fence in place until every affected component is healthy.
	for _, part := range manifest.Components {
		add(part.Name, orchestrator.ActionApply, part.Name+".internal-start")
	}
	for _, part := range manifest.Components {
		add(part.Name, orchestrator.ActionVerify, part.Name+".health-check")
	}
	add(manifest.Components[0].Name, orchestrator.ActionVerify, "verified-before-release")
	for _, part := range manifest.Components {
		add(part.Name, orchestrator.ActionApply, part.Name+".maintenance-exit")
	}
	result, err := engine.ExecuteVerifiedPlan(ctx, journal, plan, runner)
	retain = result.OperationID != ""
	if !retain {
		return StagingUpdateResult{Result: result}, err
	}
	return StagingUpdateResult{Result: result, Workspace: dir}, err
}

type componentArchiveIdentity struct {
	path   string
	digest string
}

type stagingRunner struct {
	service                    Service
	request                    PreflightRequest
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
}

func (r *stagingRunner) BindOperation(id string) error {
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
		current, err := r.service.preflight(ctx, r.request, r.protectedPaths)
		if err != nil {
			return err
		}
		if current.ArtifactSHA256 != r.digest {
			return errors.New("artifact identity changed under operation lock")
		}
		return nil
	}
	component := step.Component
	if step.Command == "verified-before-release" {
		return nil
	}
	if step.Command == component+".maintenance-exit" {
		r.trafficReleaseStarted = true
	}
	if step.Command == component+".maintenance-enter" {
		r.entered = append(r.entered, component)
	}
	if (step.Action == orchestrator.ActionApply && step.Command != component+".maintenance-exit") || step.Action == orchestrator.ActionDockerDown {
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
	}
	if err := r.run(ctx, step.Command); err != nil {
		if errors.Is(err, workflow.ErrExternalExecutionUncertain) {
			r.externalExecutionUncertain = true
		}
		return err
	}
	if step.Command == component+".snapshot-backup" {
		r.backedUp = append(r.backedUp, component)
	}
	if step.Action == orchestrator.ActionVerify {
		return r.checkVersion(ctx, component, r.targets[component])
	}
	return nil
}

func (r *stagingRunner) checkVersion(ctx context.Context, component, target string) error {
	actual, err := (version.FileSource{Path: r.request.VersionFiles[component]}).Detect(ctx)
	if err != nil {
		return err
	}
	expected, err := version.Parse(target, version.SchemeAuto)
	if err != nil || !version.Equivalent(actual, expected) {
		return fmt.Errorf("installed version mismatch for %q", component)
	}
	return nil
}

func (r *stagingRunner) run(ctx context.Context, name string) error {
	plan, ok := r.commands[name]
	if !ok {
		return fmt.Errorf("unconfigured stage %q", name)
	}
	return workflow.Run(ctx, plan, nil)
}

// Recovery is compensating execution, not a new update or a downgrade request.
// The failed operation remains blocked for operator reconciliation.
func (r *stagingRunner) RecoverFailure(ctx context.Context) error {
	if r.externalExecutionUncertain {
		return errors.Join(errors.New("external termination unverified; offline operator recovery required"), writeRecoveryFile(r.workspace, "recovery-status.txt", []byte("external termination unverified; offline operator recovery required\n")))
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
		if recoveryErr == nil {
			for i := len(r.backedUp) - 1; i >= 0; i-- {
				component := r.backedUp[i]
				if err := r.run(ctx, component+".rollback"); err != nil {
					recoveryErr = errors.Join(recoveryErr, err)
					continue
				}
				if err := r.checkVersion(ctx, component, r.sources[component]); err != nil {
					recoveryErr = errors.Join(recoveryErr, err)
				}
			}
		}
	}
	if recoveryErr == nil {
		for _, component := range r.entered {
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
	status := "compensation completed; manual reconciliation required\n"
	if recoveryErr != nil {
		status = "compensation failed; manual reconciliation required\n"
	}
	if err := writeRecoveryFile(r.workspace, "recovery-status.txt", []byte(status)); err != nil {
		recoveryErr = errors.Join(recoveryErr, err)
	}
	return recoveryErr
}
