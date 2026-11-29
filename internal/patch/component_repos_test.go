package patch

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestBuildComponentRepositoryPlan(t *testing.T) {
	repo := t.TempDir()

	git := func(args ...string) {
		t.Helper()

		cmd := exec.Command("git", args...)
		cmd.Dir = repo

		output, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf(
				"git %v failed: %v\n%s",
				args, err, output,
			)
		}
	}

	git("init")
	git("config", "user.email", "test@example.com")
	git("config", "user.name", "Toolbox Test")

	filePath := filepath.Join(repo, "test.txt")

	if err := os.WriteFile(
		filePath,
		[]byte("version one"),
		0600,
	); err != nil {
		t.Fatal(err)
	}

	git("add", "test.txt")
	git("commit", "-m", "first version")
	git("tag", "v1")

	if err := os.WriteFile(
		filePath,
		[]byte("version two"),
		0600,
	); err != nil {
		t.Fatal(err)
	}

	git("add", "test.txt")
	git("commit", "-m", "second version")
	git("tag", "v2")

	releases := []Manifest{
		{
			Version: "1.0",
			PackageVersion: PackageVersion{
				Baadbaan:  "v1",
				Technical: "1",
				Docker:    "1",
				Toolbox:   "1",
				Discovery: "1",
			},
		},
		{
			Version: "1.1",
			PackageVersion: PackageVersion{
				Baadbaan:  "v2",
				Technical: "1",
				Docker:    "1",
				Toolbox:   "1",
				Discovery: "1",
			},
		},
	}

	plans, err := BuildComponentRepositoryPlan(
		releases,
		map[string]string{
			"baadbaan": repo,
		},
	)
	if err != nil {
		t.Fatal(err)
	}

	if len(plans) != 1 {
		t.Fatalf(
			"expected one plan, got %d",
			len(plans),
		)
	}

	plan := plans[0]

	if plan.Name != "baadbaan" {
		t.Fatalf("unexpected component: %q", plan.Name)
	}

	if plan.FromTag != "v1" || plan.ToTag != "v2" {
		t.Fatalf(
			"unexpected version range: %s -> %s",
			plan.FromTag,
			plan.ToTag,
		)
	}

	if plan.FromCommit == "" || plan.ToCommit == "" {
		t.Fatal("resolved commits must not be empty")
	}

	if plan.FromCommit == plan.ToCommit {
		t.Fatal("expected different Git commits")
	}
}

func TestBuildComponentRepositoryPlanMissingPath(t *testing.T) {
	releases := []Manifest{
		{
			Version: "1.0",
			PackageVersion: PackageVersion{
				Baadbaan:  "1",
				Technical: "1",
				Docker:    "v1",
				Toolbox:   "1",
				Discovery: "1",
			},
		},
		{
			Version: "1.1",
			PackageVersion: PackageVersion{
				Baadbaan:  "1",
				Technical: "1",
				Docker:    "v2",
				Toolbox:   "1",
				Discovery: "1",
			},
		},
	}

	_, err := BuildComponentRepositoryPlan(
		releases,
		map[string]string{},
	)

	if err == nil {
		t.Fatal("expected missing repository error")
	}

	if !strings.Contains(err.Error(), "docker") {
		t.Fatalf("unexpected error: %v", err)
	}
}
