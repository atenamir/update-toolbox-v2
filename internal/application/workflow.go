package application

import (
	"context"
	"fmt"

	"github.com/atenamir/update-toolbox-v2/internal/orchestrator"
	"github.com/atenamir/update-toolbox-v2/internal/runtimeconfig"
	"github.com/atenamir/update-toolbox-v2/internal/workflow"
)

// WorkflowPlanRequest binds the exact verified bundle and installed versions
// to one JSON-configured component command plan. This operation is read-only.
type WorkflowPlanRequest struct {
	Preflight PreflightRequest `json:"preflight"`
	Component string           `json:"component"`
}

type WorkflowPlanResult struct {
	Preflight  PreflightResult         `json:"preflight"`
	Commands   workflow.Plan           `json:"commands"`
	V1Coverage orchestrator.V1Coverage `json:"v1_coverage"`
}

// PlanWorkflow performs the same no-downgrade and target verification as
// CLI/API preflight before exposing an operator-configured command sequence.
func (s Service) PlanWorkflow(ctx context.Context, cfg runtimeconfig.Config, r WorkflowPlanRequest) (WorkflowPlanResult, error) {
	var zero WorkflowPlanResult
	preflight, err := s.Preflight(ctx, r.Preflight)
	if err != nil {
		return zero, err
	}
	if err := VerifyConfiguredBundleTrust(cfg, r.Preflight.BundlePath, preflight.ArtifactSHA256); err != nil {
		return zero, err
	}
	found := false
	for _, component := range preflight.Components {
		if component == r.Component {
			found = true
			break
		}
	}
	if !found {
		return zero, fmt.Errorf("component %q is not changed by this verified bundle", r.Component)
	}
	commands, err := workflow.BuildPlan(cfg, r.Component)
	if err != nil {
		return zero, fmt.Errorf("resolve command workflow: %w", err)
	}
	return WorkflowPlanResult{Preflight: preflight, Commands: commands, V1Coverage: orchestrator.CheckV1Coverage(r.Component, cfg.Workflows[r.Component])}, nil
}
