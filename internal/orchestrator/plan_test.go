package orchestrator

import (
	"testing"

	"github.com/atenamir/update-toolbox-v2/internal/patch"
)

func validTestBundle() patch.BundleManifest {
	return patch.BundleManifest{
		Format:      "toolbox-v2-bundle-v1",
		FromVersion: "1.0.0",
		ToVersion:   "1.1.0",
		Components: []patch.BundleComponent{
			{
				Name:        "baadbaan",
				FromVersion: "2.0",
				ToVersion:   "2.1",
				Archive:     "components/baadbaan.tar.gz",
				Size:        100,
			},
			{
				Name:        "docker",
				FromVersion: "3.0",
				ToVersion:   "3.1",
				Archive:     "components/docker.tar.gz",
				Size:        200,
			},
		},
	}
}

func TestBuildExecutionPlan(t *testing.T) {
	bundle := validTestBundle()

	plan, err := BuildExecutionPlan(bundle)
	if err != nil {
		t.Fatal(err)
	}

	expected := []struct {
		component string
		action    Action
	}{
		{"baadbaan", ActionPreflight},
		{"baadbaan", ActionBackup},
		{"baadbaan", ActionApply},
		{"baadbaan", ActionVerify},
		{"docker", ActionPreflight},
		{"docker", ActionBackup},
		{"docker", ActionApply},
		{"docker", ActionVerify},
		{"docker", ActionDockerDown},
	}

	if len(plan.Steps) != len(expected) {
		t.Fatalf(
			"got %d steps, want %d",
			len(plan.Steps),
			len(expected),
		)
	}

	for i, want := range expected {
		got := plan.Steps[i]

		if got.Number != i+1 ||
			got.Component != want.component ||
			got.Action != want.action {
			t.Fatalf(
				"step %d: got %+v, want %+v",
				i+1, got, want,
			)
		}
	}
}

func TestBuildExecutionPlanRejectsDuplicate(t *testing.T) {
	bundle := validTestBundle()
	bundle.Components = append(
		bundle.Components,
		bundle.Components[1],
	)

	if _, err := BuildExecutionPlan(bundle); err == nil {
		t.Fatal("expected duplicate component error")
	}
}

func TestBuildExecutionPlanRejectsWrongOrder(t *testing.T) {
	bundle := validTestBundle()
	bundle.Components[0], bundle.Components[1] =
		bundle.Components[1], bundle.Components[0]

	if _, err := BuildExecutionPlan(bundle); err == nil {
		t.Fatal("expected component order error")
	}
}

func TestBuildExecutionPlanWithoutDocker(t *testing.T) {
	bundle := validTestBundle()
	bundle.Components = bundle.Components[:1]

	plan, err := BuildExecutionPlan(bundle)
	if err != nil {
		t.Fatal(err)
	}

	if len(plan.Steps) != 4 {
		t.Fatalf(
			"got %d steps, want 4",
			len(plan.Steps),
		)
	}

	for _, step := range plan.Steps {
		if step.Action == ActionDockerDown {
			t.Fatal("unexpected DockerDown step")
		}
	}
}

func TestBuildExecutionPlanRejectsInvalidVersion(t *testing.T) {
	bundle := validTestBundle()
	bundle.ToVersion = bundle.FromVersion

	if _, err := BuildExecutionPlan(bundle); err == nil {
		t.Fatal("expected invalid version error")
	}
}
