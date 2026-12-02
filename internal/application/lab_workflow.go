package application

import (
	"context"
	"errors"
	"fmt"
	"os"
	"reflect"
	"runtime"
	"strings"

	"github.com/atenamir/update-toolbox-v2/internal/engine"
	"github.com/atenamir/update-toolbox-v2/internal/orchestrator"
	"github.com/atenamir/update-toolbox-v2/internal/patch"
	"github.com/atenamir/update-toolbox-v2/internal/runtimeconfig"
	"github.com/atenamir/update-toolbox-v2/internal/servicebackup"
	"github.com/atenamir/update-toolbox-v2/internal/workflow"
)

type LabWorkflowRequest struct {
	Workflow  WorkflowPlanRequest
	BackupDir string
}

// RunLabWorkflow is an explicitly gated WSL laboratory command-execution test,
// not an update/rollback implementation. It verifies the bundle versions and
// complete pre-existing service backup before running trusted JSON commands.
func (s Service) RunLabWorkflow(ctx context.Context, cfg runtimeconfig.Config, r LabWorkflowRequest) (engine.Result, error) {
	var zero engine.Result
	if ctx == nil {
		return zero, errors.New("context required")
	}
	if runtime.GOOS != "linux" || !runningUnderWSL() {
		return zero, errors.New("configured command execution currently restricted to isolated Linux WSL lab")
	}
	if cfg.StateDir == "" {
		return zero, errors.New("persistent state_dir must be configured")
	}
	plan, err := s.PlanWorkflow(ctx, cfg, r.Workflow)
	if err != nil {
		return zero, err
	}
	if !plan.V1Coverage.Complete {
		return zero, fmt.Errorf("unsafe V1 workflow for %q: exact stage order required (%d missing command stages)", r.Workflow.Component, len(plan.V1Coverage.Missing))
	}
	healthName := r.Workflow.Component + ".health-check"
	if _, ok := cfg.Commands[healthName]; !ok {
		return zero, fmt.Errorf("required health check %q is not configured", healthName)
	}
	healthConfig := cfg
	healthConfig.Workflows = map[string][]string{r.Workflow.Component: {healthName}}
	health, err := workflow.BuildPlan(healthConfig, r.Workflow.Component)
	if err != nil {
		return zero, err
	}
	snapshot, cleanup, err := patch.CaptureBundleSnapshot(r.Workflow.Preflight.BundlePath)
	if err != nil {
		return zero, err
	}
	defer cleanup()
	r.Workflow.Preflight.BundlePath = snapshot
	for i := range plan.Commands.Steps {
		for j, arg := range plan.Commands.Steps[i].Args {
			if arg == "{bundle_snapshot}" {
				plan.Commands.Steps[i].Args[j] = snapshot
			}
		}
	}
	backup, err := servicebackup.Verify(r.BackupDir)
	if err != nil {
		return zero, fmt.Errorf("verify complete service backup: %w", err)
	}
	if backup.Service != r.Workflow.Component {
		return zero, fmt.Errorf("backup service %q differs from requested component", backup.Service)
	}
	journal, err := orchestrator.OpenJournal(cfg.StateDir)
	if err != nil {
		return zero, err
	}
	steps := make([]orchestrator.Step, 0, len(plan.Commands.Steps)+3)
	add := func(action orchestrator.Action, name string) {
		steps = append(steps, orchestrator.Step{Number: len(steps) + 1,
			Component: r.Workflow.Component, Action: action, Command: name})
	}
	add(orchestrator.ActionPreflight, "")
	add(orchestrator.ActionBackup, "")
	for _, command := range plan.Commands.Steps {
		add(orchestrator.ActionApply, command.Name)
	}
	add(orchestrator.ActionVerify, "")
	execPlan := orchestrator.ExecutionPlan{
		FromVersion: plan.Preflight.FromVersion, ToVersion: plan.Preflight.ToVersion, Steps: steps,
	}
	return engine.ExecuteVerifiedPlan(ctx, journal, execPlan, &labRunner{
		commands: plan.Commands, health: health, backupDir: r.BackupDir,
		source: s, request: r.Workflow.Preflight, expected: plan.Preflight,
		createBackup: func(ctx context.Context, component string) (string, error) {
			return servicebackup.CreateFromHostDocker(ctx, cfg, component)
		},
	})
}

func runningUnderWSL() bool {
	file, err := os.ReadFile("/proc/sys/kernel/osrelease")
	if err != nil {
		return false
	}
	return strings.Contains(strings.ToLower(string(file)), "microsoft")
}

type labRunner struct {
	commands     workflow.Plan
	health       workflow.Plan
	backupDir    string
	source       Service
	request      PreflightRequest
	expected     PreflightResult
	createBackup func(context.Context, string) (string, error)
}

func (l *labRunner) RunStep(ctx context.Context, step orchestrator.Step) error {
	switch step.Action {
	case orchestrator.ActionPreflight:
		// Re-run the same strict version and bundle verification *under* the
		// exclusive operation lock. Earlier planning is not a mutation gate.
		current, err := l.source.Preflight(ctx, l.request)
		if err != nil {
			return fmt.Errorf("locked preflight: %w", err)
		}
		if current.ArtifactSHA256 == "" || current.ArtifactSHA256 != l.expected.ArtifactSHA256 ||
			current.FromVersion != l.expected.FromVersion || current.ToVersion != l.expected.ToVersion ||
			!reflect.DeepEqual(current.Components, l.expected.Components) ||
			!reflect.DeepEqual(current.Target, l.expected.Target) {
			return fmt.Errorf("bundle or installed versions changed since planning")
		}
		return nil
	case orchestrator.ActionBackup:
		if l.createBackup == nil {
			return errors.New("fresh backup adapter required")
		}
		dir, err := l.createBackup(ctx, step.Component)
		if err != nil {
			return fmt.Errorf("create fresh backup under operation lock: %w", err)
		}
		l.backupDir = dir
		backup, err := servicebackup.Verify(l.backupDir)
		if err != nil {
			return err
		}
		if backup.Service != step.Component {
			return fmt.Errorf("backup component mismatch")
		}
		return nil
	case orchestrator.ActionVerify:
		if _, err := servicebackup.Verify(l.backupDir); err != nil {
			return err
		}
		return workflow.Run(ctx, l.health, nil)
	case orchestrator.ActionApply:
		for _, command := range l.commands.Steps {
			if command.Name == step.Command {
				return workflow.Run(ctx, workflow.Plan{Component: l.commands.Component,
					Steps: []workflow.Step{command}}, nil)
			}
		}
		return fmt.Errorf("unrecognized command %q", step.Command)
	default:
		return fmt.Errorf("unsupported laboratory action %q", step.Action)
	}
}
