package orchestrator

import (
	"fmt"
	"strings"

	"github.com/atenamir/update-toolbox-v2/internal/patch"
)

// Action represents a planned operation, not an executed one.
type Action string

const (
	ActionPreflight  Action = "preflight"
	ActionBackup     Action = "backup"
	ActionApply      Action = "apply"
	ActionVerify     Action = "verify"
	ActionDockerDown Action = "docker-down"
)

// Step describes one planned operation.
type Step struct {
	Number    int    `json:"number"`
	Component string `json:"component,omitempty"`
	Command   string `json:"command,omitempty"`
	Action    Action `json:"action"`
}

// ExecutionPlan is a dry-run plan for a verified bundle.
type ExecutionPlan struct {
	FromVersion string `json:"from_version"`
	ToVersion   string `json:"to_version"`
	Steps       []Step `json:"steps"`
}

var componentOrder = []string{
	"baadbaan",
	"technical",
	"docker",
	"toolbox",
	"discovery",
}

// BuildExecutionPlan creates a deterministic dry-run plan.
//
// IMPORTANT:
// The caller must first verify/extract the bundle.
// This function neither accesses servers nor changes files.
func BuildExecutionPlan(
	bundle patch.BundleManifest,
) (ExecutionPlan, error) {
	plan := ExecutionPlan{
		FromVersion: bundle.FromVersion,
		ToVersion:   bundle.ToVersion,
		Steps:       []Step{},
	}

	if bundle.Format != "toolbox-v2-bundle-v1" {
		return plan, fmt.Errorf(
			"unsupported bundle format %q",
			bundle.Format,
		)
	}

	if strings.TrimSpace(bundle.FromVersion) == "" ||
		strings.TrimSpace(bundle.ToVersion) == "" {
		return plan, fmt.Errorf("bundle versions are required")
	}

	if bundle.FromVersion == bundle.ToVersion {
		return plan, fmt.Errorf(
			"source and target versions must differ",
		)
	}

	if len(bundle.Components) == 0 {
		return plan, fmt.Errorf("bundle has no components")
	}

	seen := make(map[string]bool)
	previousOrder := -1
	hasDocker := false

	addStep := func(component string, action Action) {
		plan.Steps = append(plan.Steps, Step{
			Number:    len(plan.Steps) + 1,
			Component: component,
			Action:    action,
		})
	}

	for _, component := range bundle.Components {
		index := -1

		for i, name := range componentOrder {
			if component.Name == name {
				index = i
				break
			}
		}

		if index == -1 {
			return ExecutionPlan{}, fmt.Errorf(
				"unknown component %q",
				component.Name,
			)
		}

		if seen[component.Name] {
			return ExecutionPlan{}, fmt.Errorf(
				"duplicate component %q",
				component.Name,
			)
		}
		seen[component.Name] = true

		if index <= previousOrder {
			return ExecutionPlan{}, fmt.Errorf(
				"components are not in canonical order",
			)
		}
		previousOrder = index

		if strings.TrimSpace(component.FromVersion) == "" ||
			strings.TrimSpace(component.ToVersion) == "" ||
			component.FromVersion == component.ToVersion {
			return ExecutionPlan{}, fmt.Errorf(
				"invalid version range for %q",
				component.Name,
			)
		}

		if component.Archive !=
			"components/"+component.Name+".tar.gz" {
			return ExecutionPlan{}, fmt.Errorf(
				"invalid archive path for %q",
				component.Name,
			)
		}

		if component.Size < 0 {
			return ExecutionPlan{}, fmt.Errorf(
				"invalid archive size for %q",
				component.Name,
			)
		}

		if component.Name == "docker" {
			hasDocker = true
		}

		addStep(component.Name, ActionPreflight)
		addStep(component.Name, ActionBackup)
		addStep(component.Name, ActionApply)
		addStep(component.Name, ActionVerify)
	}

	// V1 performs DockerDown after component update work.
	// This is only a placeholder in the dry-run plan.
	// Its actual execution and necessity require review.
	if hasDocker {
		addStep("docker", ActionDockerDown)
	}

	return plan, nil
}
