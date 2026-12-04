package orchestrator

import (
	"fmt"

	"github.com/atenamir/update-toolbox-v2/internal/patch"
)

// V1Stage is an explicit, read-only record of the stage order implemented in
// the supplied V1 source. Keeping it separate from JSON executable commands
// prevents a partially configured command list from masquerading as full V1
// functional parity. It does NOT run the stage.
type V1Stage struct {
	Name   string `json:"name"`
	Action Action `json:"action"`
}

var v1Stages = map[string][]V1Stage{
	"baadbaan": {
		{"vmanager-backup", ActionBackup},
		{"permissions-before", ActionApply},
		{"git-backup", ActionBackup},
		{"database-backup", ActionBackup},
		{"config-clear-before", ActionApply},
		{"files-apply", ActionApply},
		{"composer-autoload", ActionApply},
		{"config-clear-after", ActionApply},
		{"database-migrate", ActionApply},
		{"view-clear", ActionApply},
		{"vmanager-restore", ActionApply},
		{"config-clear-final", ActionApply},
		{"config-cache", ActionApply},
		{"permissions-after", ActionApply},
		{"restart-service", ActionApply},
	},
	"technical": {
		{"permissions-before", ActionApply},
		{"git-backup", ActionBackup},
		{"database-backup", ActionBackup},
		{"config-clear-before", ActionApply},
		{"files-apply", ActionApply},
		{"composer-autoload", ActionApply},
		{"config-clear-after", ActionApply},
		{"database-migrate", ActionApply},
		{"view-clear", ActionApply},
		{"config-clear-final", ActionApply},
		{"config-cache", ActionApply},
		{"permissions-after", ActionApply},
		{"restart-service", ActionApply},
	},
	"docker": {
		{"git-backup", ActionBackup},
		{"files-apply", ActionApply},
		{"supervisor-reload", ActionApply},
	},
	"toolbox": {
		{"git-backup", ActionBackup},
		{"files-apply", ActionApply},
	},
	"discovery": {
		{"git-backup", ActionBackup},
		{"files-apply", ActionApply},
		{"restart-service", ActionApply},
	},
}

// BuildV1ParityPlan expands a verified bundle into the exact V1 *stage order*
// for inspection by CLI and API. All resulting steps remain descriptive.
// Execution requires separately implemented and tested stage adapters.
func BuildV1ParityPlan(bundle patch.BundleManifest) (ExecutionPlan, error) {
	if _, err := BuildExecutionPlan(bundle); err != nil {
		return ExecutionPlan{}, err
	}
	plan := ExecutionPlan{FromVersion: bundle.FromVersion, ToVersion: bundle.ToVersion}
	add := func(component string, action Action, command string) {
		plan.Steps = append(plan.Steps, Step{
			Number: len(plan.Steps) + 1, Component: component, Action: action, Command: command,
		})
	}
	for _, part := range bundle.Components {
		stages, exists := v1Stages[part.Name]
		if !exists {
			return ExecutionPlan{}, fmt.Errorf("unknown V1 component %q", part.Name)
		}
		add(part.Name, ActionPreflight, "verify-installed-version")
		for _, stage := range stages {
			add(part.Name, stage.Action, stage.Name)
		}
		add(part.Name, ActionVerify, "verify-updated-component")
	}
	for _, part := range bundle.Components {
		if part.Name == "docker" {
			add("docker", ActionDockerDown, "docker-down-after-component-updates")
		}
	}
	return plan, nil
}
