package application

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/atenamir/update-toolbox-v2/internal/patch"
	"github.com/atenamir/update-toolbox-v2/internal/runtimeconfig"
	"github.com/atenamir/update-toolbox-v2/internal/selfupdate"
	"github.com/atenamir/update-toolbox-v2/internal/workflow"
)

// SelfUpdateExecution is an explicit capability. The production CLI creates
// it only after proving that it is an administrator process independent of the
// managed API service. HTTP handlers deliberately never receive it.
type SelfUpdateExecution struct {
	Target     string
	Supervisor selfupdate.Supervisor
}

type integratedSelfUpdate struct {
	target      string
	versionFile string
	candidate   string
	release     selfupdate.Release
	signature   []byte
	supervisor  selfupdate.Supervisor
}

// NewSelfUpdateExecution prevalidates every trusted hook before any service is
// stopped. The health hook must receive the exact expected version.
func NewSelfUpdateExecution(cfg runtimeconfig.Config, target string) (*SelfUpdateExecution, error) {
	if !filepath.IsAbs(target) || filepath.Clean(target) != target || filepath.Dir(target) != cfg.InstallationRoots["toolbox"] {
		return nil, errors.New("installed Toolbox executable must be inside its approved installation root")
	}
	plans := map[string]workflow.Plan{}
	for _, suffix := range []string{"stop", "confirm-stopped", "start", "health"} {
		local := cfg
		local.Workflows = map[string][]string{"toolbox": {"toolbox.self-update-" + suffix}}
		plan, err := workflow.BuildPlan(local, "toolbox")
		if err != nil {
			return nil, err
		}
		plans[suffix] = plan
	}
	found := false
	for _, arg := range plans["health"].Steps[0].Args {
		found = found || arg == "{expected_version}"
	}
	if !found {
		return nil, errors.New("self-update health hook requires {expected_version} argument")
	}
	run := func(name string) func(context.Context) error {
		return func(ctx context.Context) error { return workflow.Run(ctx, plans[name], nil) }
	}
	hooks := selfupdate.Supervisor{
		Stop:           run("stop"),
		ConfirmStopped: run("confirm-stopped"),
		Start:          run("start"),
		Health: func(ctx context.Context, expected string) error {
			plan := plans["health"]
			step := plan.Steps[0]
			step.Args = append([]string(nil), step.Args...)
			for i, arg := range step.Args {
				if arg == "{expected_version}" {
					step.Args[i] = expected
				}
			}
			plan.Steps = []workflow.Step{step}
			return workflow.Run(ctx, plan, nil)
		},
	}
	return &SelfUpdateExecution{Target: target, Supervisor: hooks}, nil
}

func prepareIntegratedSelfUpdate(ctx context.Context, cfg runtimeconfig.Config, manifest patch.BundleManifest, artifactDir string, component patch.BundleComponent, capability *SelfUpdateExecution) (*integratedSelfUpdate, error) {
	if capability == nil {
		return nil, errors.New("Toolbox replacement requires an independent CLI self-update capability")
	}
	if manifest.SelfUpdate == nil {
		return nil, errors.New("changed Toolbox component is missing signed self-update artifacts")
	}
	if filepath.Dir(capability.Target) != cfg.InstallationRoots["toolbox"] {
		return nil, errors.New("self-update executable inventory changed")
	}
	execution := capability
	if execution.Supervisor.Stop == nil || execution.Supervisor.ConfirmStopped == nil || execution.Supervisor.Start == nil || execution.Supervisor.Health == nil {
		var err error
		execution, err = NewSelfUpdateExecution(cfg, capability.Target)
		if err != nil {
			return nil, err
		}
	}
	versionFile := cfg.VersionFiles["toolbox"]
	if versionFile != filepath.Join(filepath.Dir(capability.Target), "version.txt") {
		return nil, errors.New("integrated self-update requires version.txt beside the installed binary")
	}
	root := filepath.Join(artifactDir, "self-update")
	manifestPath := filepath.Join(root, "release.json")
	candidatePath := filepath.Join(root, "update-toolbox")
	signaturePath := filepath.Join(root, "release.sig")
	release, err := selfupdate.ReadRelease(manifestPath)
	if err != nil {
		return nil, err
	}
	if release.From != component.FromVersion || release.To != component.ToVersion {
		return nil, errors.New("self-update release does not match Toolbox component transition")
	}
	digest, err := patch.HashBundleSnapshot(ctx, candidatePath)
	if err != nil || digest != release.SHA256 || digest != manifest.SelfUpdate.Candidate.SHA256 {
		return nil, errors.New("self-update candidate identity mismatch")
	}
	signature, err := patch.ReadSignature(signaturePath)
	if err != nil {
		return nil, err
	}
	if err := selfupdate.Verify(release, component.FromVersion, cfg.Target.OS, cfg.Target.Arch, cfg.BundlePublicKey, signature); err != nil {
		return nil, fmt.Errorf("authenticate integrated self-update: %w", err)
	}
	if _, err := os.Lstat(capability.Target); err != nil {
		return nil, err
	}
	return &integratedSelfUpdate{target: execution.Target, versionFile: versionFile, candidate: candidatePath, release: release, signature: signature, supervisor: execution.Supervisor}, nil
}
