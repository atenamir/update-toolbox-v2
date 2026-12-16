package application

import (
	"context"
	"fmt"
	"strings"

	"github.com/atenamir/update-toolbox-v2/internal/engine"
	"github.com/atenamir/update-toolbox-v2/internal/orchestrator"
	"github.com/atenamir/update-toolbox-v2/internal/patch"
	"github.com/atenamir/update-toolbox-v2/internal/runtimeconfig"
	toolboxversion "github.com/atenamir/update-toolbox-v2/internal/version"
)

// PreflightRequest refers to an on-disk bundle and the installed version files
// for every changed component. Neither CLI nor HTTP handler should duplicate
// these safety rules.
type PreflightRequest struct {
	BundlePath     string            `json:"bundle_path"`
	VersionFiles   map[string]string `json:"version_files"`
	VersionSchemes map[string]string `json:"version_schemes,omitempty"`
}

type PreflightResult struct {
	ArtifactSHA256 string `json:"artifact_sha256"`

	Allowed     bool                       `json:"allowed"`
	Target      runtimeconfig.Target       `json:"target"`
	Host        runtimeconfig.Host         `json:"host"`
	FromVersion string                     `json:"from_version"`
	ToVersion   string                     `json:"to_version"`
	Components  []string                   `json:"components"`
	Plan        orchestrator.ExecutionPlan `json:"plan"`
	V1StagePlan orchestrator.ExecutionPlan `json:"v1_stage_plan"`
}

// Service is a shared, read-only application layer for the Cobra CLI and the
// HTTP API. The actual installer must run this guard again using an immutable
// authenticated artifact and installed-version snapshot immediately before
// any mutation.
type Service struct {
	// OperationID is set only by trusted async admission, never request JSON.
	OperationID string
	Host        func() runtimeconfig.Host
	// Progress is optional and receives durable non-terminal update checkpoints.
	Progress func(engine.Result)
	// Log receives safe, human-readable update events for interactive CLI output.
	Log func(string)
	// SelfUpdate is present only for an independent production CLI process.
	// Live API services intentionally leave this nil.
	SelfUpdate *SelfUpdateExecution
}

func (s Service) Preflight(ctx context.Context, request PreflightRequest) (PreflightResult, error) {
	return s.preflight(ctx, request, nil)
}

func (s Service) preflight(ctx context.Context, request PreflightRequest, protected map[string][]string) (PreflightResult, error) {
	var empty PreflightResult
	if ctx == nil {
		return empty, fmt.Errorf("context is required")
	}
	if strings.TrimSpace(request.BundlePath) == "" {
		return empty, fmt.Errorf("bundle path is required")
	}
	snapshot, cleanup, err := patch.CaptureBundleSnapshotInContext(ctx, "", request.BundlePath)
	if err != nil {
		return empty, err
	}
	defer cleanup()
	request.BundlePath = snapshot
	return s.preflightSnapshot(ctx, request, protected)
}

func (s Service) preflightSnapshot(ctx context.Context, request PreflightRequest, protected map[string][]string) (PreflightResult, error) {
	var empty PreflightResult
	if ctx == nil {
		return empty, fmt.Errorf("context is required")
	}
	if err := ctx.Err(); err != nil {
		return empty, err
	}
	if strings.TrimSpace(request.BundlePath) == "" {
		return empty, fmt.Errorf("bundle path is required")
	}
	detect := s.Host
	if detect == nil {
		detect = runtimeconfig.DetectHost
	}
	host := detect()
	// Fail closed on old packages without an explicit Linux OS target.
	bundle, digest, err := patch.CheckPrivateBundleSnapshotTargetContext(ctx, request.BundlePath, host, protected)
	if err != nil {
		return empty, fmt.Errorf("verify bundle and target: %w", err)
	}
	if bundle.Target == nil {
		return empty, fmt.Errorf("target metadata is required")
	}
	if bundle.Target.OS != "linux" {
		return empty, fmt.Errorf("customer execution currently requires Linux target, got %q", bundle.Target.OS)
	}
	policies := make(map[string]toolboxversion.TransitionPolicy, len(bundle.Components))
	known := make(map[string]bool, len(bundle.Components))
	components := make([]string, 0, len(bundle.Components))
	for _, part := range bundle.Components {
		name := part.Name
		known[name] = true
		components = append(components, name)
		if strings.TrimSpace(request.VersionFiles[name]) == "" {
			return empty, fmt.Errorf("installed version file required for %q", name)
		}
		scheme := toolboxversion.SchemeAuto
		if raw, ok := request.VersionSchemes[name]; ok {
			scheme = toolboxversion.Scheme(strings.ToLower(strings.TrimSpace(raw)))
			if scheme == "" {
				return empty, fmt.Errorf("empty version scheme for %q", name)
			}
		}
		// Downgrade, same-version and unordered transitions are NEVER configurable
		// through either transport. For opaque tags, establish a trusted release
		// order before attempting a customer update.
		policies[name] = toolboxversion.TransitionPolicy{Scheme: scheme}
	}
	for name := range request.VersionFiles {
		if !known[name] {
			return empty, fmt.Errorf("unexpected version file for unchanged or unknown component %q", name)
		}
	}
	for name := range request.VersionSchemes {
		if !known[name] {
			return empty, fmt.Errorf("unexpected version scheme for unchanged or unknown component %q", name)
		}
	}
	if err := patch.CheckInstalledComponentVersionsWithContext(ctx, bundle, request.VersionFiles, policies); err != nil {
		return empty, fmt.Errorf("component preflight: %w", err)
	}
	plan, err := orchestrator.BuildExecutionPlan(bundle)
	if err != nil {
		return empty, fmt.Errorf("build execution plan: %w", err)
	}
	v1Plan, err := orchestrator.BuildV1ParityPlan(bundle)
	if err != nil {
		return empty, fmt.Errorf("build V1 stage parity plan: %w", err)
	}
	return PreflightResult{
		ArtifactSHA256: digest, Allowed: true, Target: *bundle.Target, Host: host,
		FromVersion: bundle.FromVersion, ToVersion: bundle.ToVersion,
		Components: components, Plan: plan, V1StagePlan: v1Plan,
	}, nil
}
