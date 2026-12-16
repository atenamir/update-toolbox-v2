package application

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"runtime"

	"github.com/atenamir/update-toolbox-v2/internal/orchestrator"
	"github.com/atenamir/update-toolbox-v2/internal/runtimeconfig"
	"github.com/atenamir/update-toolbox-v2/internal/selfupdate"
	"github.com/atenamir/update-toolbox-v2/internal/workflow"
)

// ReconcileForwardStaging archives an interrupted release without replaying
// a migration, restoring SQL or reopening traffic. An operator must first
// independently finish the release, establish writer safety, and approve
// public read-only health probes. A failed operation is not rewritten as
// successful. This is intentionally separate from compensation.
func ReconcileForwardStaging(ctx context.Context, cfg runtimeconfig.Config, id string) (resultErr error) {
	return ReconcileForwardWithCapability(ctx, cfg, id, nil)
}

func ReconcileForwardWithCapability(ctx context.Context, cfg runtimeconfig.Config, id string, capability *SelfUpdateExecution) (resultErr error) {
	if ctx == nil || runtime.GOOS != "linux" || !cfg.ExecutionEnabled() {
		return errors.New("forward reconciliation requires an explicit Linux execution configuration")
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
		return errors.New("exact unresolved operation required")
	}
	verified, releaseAttempted, selfUpdateCommit := false, false, false
	for _, item := range state.Steps {
		if item.Step.Command == "verified-before-release" && item.Status == orchestrator.StatusSucceeded {
			verified = true
		}
		if item.Step.Command == item.Step.Component+".maintenance-exit" && item.Status != orchestrator.StatusPending {
			releaseAttempted = true
		}
		if item.Step.Command == "toolbox.self-update-finalize" && item.Status != orchestrator.StatusPending {
			selfUpdateCommit = true
			releaseAttempted = true
		}
	}
	if !verified || !releaseAttempted {
		return errors.New("durable verified checkpoint and release attempt required")
	}
	p, workspace, err := findRecoveryWorkspace(cfg.StateDir, id)
	if err != nil {
		return err
	}
	if len(p.Targets) == 0 || len(p.Targets) != len(p.Sources) || len(p.Targets) != len(p.Versions) {
		return errors.New("complete operation-bound target inventory required")
	}
	r := stagingRunner{request: PreflightRequest{VersionFiles: p.Versions}}
	if p.SelfUpdate != nil {
		if !selfUpdateCommit || capability == nil || filepath.Clean(capability.Target) != p.SelfUpdate.Target || filepath.Dir(p.SelfUpdate.Target) != cfg.InstallationRoots["toolbox"] {
			return errors.New("self-update commit capability or inventory mismatch")
		}
		execution, err := NewSelfUpdateExecution(cfg, p.SelfUpdate.Target)
		if err != nil {
			return err
		}
		r.selfUpdate = &integratedSelfUpdate{target: execution.Target, versionFile: p.Versions["toolbox"], release: p.SelfUpdate.Release, supervisor: execution.Supervisor}
		pending, err := selfupdate.HasPending(execution.Target)
		if err != nil {
			return err
		}
		if pending {
			if err := selfupdate.Finalize(ctx, execution.Target); err != nil {
				return err
			}
		}
	}
	// Build every probe before executing any of them. Commands originate
	// exclusively from the current trusted operator configuration.
	var probes []workflow.Plan
	for _, component := range []string{"baadbaan", "technical", "docker", "toolbox", "discovery"} {
		target, ok := p.Targets[component]
		if !ok {
			continue
		}
		if target == "" || p.Sources[component] == "" || p.Versions[component] == "" || p.Versions[component] != cfg.VersionFiles[component] {
			return fmt.Errorf("forward recovery inventory changed for %q", component)
		}
		if err := r.checkVersion(ctx, component, target); err != nil {
			return err
		}
		local := cfg
		local.Workflows = map[string][]string{component: {component + ".public-health-check"}}
		plan, err := workflow.BuildPlan(local, component)
		if err != nil {
			return err
		}
		probes = append(probes, plan)
	}
	if len(probes) != len(p.Targets) {
		return errors.New("unrecognized forward recovery component")
	}
	for _, probe := range probes {
		if err := workflow.Run(ctx, probe, nil); err != nil {
			return err
		}
		if err := r.checkVersion(ctx, probe.Component, p.Targets[probe.Component]); err != nil {
			return err
		}
	}
	if err := writeRecoveryFile(workspace, "forward-reconciliation.txt", []byte("target versions and operator-configured public health verified; original failed journal preserved\n")); err != nil {
		return err
	}
	return journal.ArchiveReconciled(lock, id)
}
