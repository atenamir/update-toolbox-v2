package orchestrator

import (
	"testing"
)

func TestV1BaadbaanStageSequenceMatchesLegacySource(t *testing.T) {
	b := validTestBundle()
	b.Components = b.Components[:1]
	plan, err := BuildV1ParityPlan(b)
	if err != nil {
		t.Fatal(err)
	}
	expected := []string{
		"verify-installed-version", "vmanager-backup", "permissions-before",
		"git-backup", "database-backup", "config-clear-before", "files-apply",
		"composer-autoload", "config-clear-after", "database-migrate",
		"view-clear", "vmanager-restore", "config-clear-final", "config-cache",
		"permissions-after", "restart-service", "verify-updated-component",
	}
	if len(plan.Steps) != len(expected) {
		t.Fatalf("V1 stage count %d want %d", len(plan.Steps), len(expected))
	}
	for i, name := range expected {
		if plan.Steps[i].Number != i+1 || plan.Steps[i].Component != "baadbaan" || plan.Steps[i].Command != name {
			t.Fatalf("step %d: %+v, want %q", i+1, plan.Steps[i], name)
		}
	}
}

func TestV1DockerUpdatesSupervisorAndDownLast(t *testing.T) {
	plan, err := BuildV1ParityPlan(validTestBundle())
	if err != nil {
		t.Fatal(err)
	}
	if plan.Steps[len(plan.Steps)-1].Command != "docker-down-after-component-updates" {
		t.Fatalf("DockerDown must follow component steps: %+v", plan.Steps)
	}
	seen := false
	for _, stage := range plan.Steps {
		if stage.Component == "docker" && stage.Command == "supervisor-reload" {
			seen = true
		}
	}
	if !seen {
		t.Fatal("missing V1 Supervisor reload")
	}
}

func TestV1StageNamesForRemainingComponents(t *testing.T) {
	for component, expected := range map[string]int{
		"technical": 13,
		"docker":    3,
		"toolbox":   2,
		"discovery": 3,
	} {
		got, exists := v1Stages[component]
		if !exists || len(got) != expected {
			t.Fatalf("%s has %d stages; expected %d", component, len(got), expected)
		}
	}
}

func TestV1CommandCoverageFailsClosedOnMissingStages(t *testing.T) {
	partial := CheckV1Coverage("baadbaan", []string{"baadbaan.composer-autoload", "baadbaan.database-migrate"})
	if partial.Complete || len(partial.Missing) != 13 {
		t.Fatalf("incomplete V1 commands incorrectly accepted: %+v", partial)
	}
	all := CheckV1Coverage("baadbaan", partial.Required)
	if !all.Complete || len(all.Missing) != 0 {
		t.Fatalf("complete V1 command names rejected: %+v", all)
	}
	unknown := CheckV1Coverage("not-real", nil)
	if unknown.Complete {
		t.Fatal("unknown component incorrectly accepted")
	}
}
