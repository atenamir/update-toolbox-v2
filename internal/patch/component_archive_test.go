package patch

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestBuildComponentArchive(t *testing.T) {
	repo := t.TempDir()
	outputDir := t.TempDir()

	git := func(args ...string) string {
		t.Helper()

		cmd := exec.Command("git", args...)
		cmd.Dir = repo

		output, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, output)
		}

		return string(output)
	}

	write := func(name, content string) {
		t.Helper()

		if err := os.WriteFile(
			filepath.Join(repo, name),
			[]byte(content),
			0600,
		); err != nil {
			t.Fatal(err)
		}
	}

	git("init")
	git("config", "user.name", "Toolbox Test")
	git("config", "user.email", "test@example.com")

	write("modified.txt", "old")
	write("deleted.txt", "delete me")

	git("add", ".")
	git("commit", "-m", "first")
	git("tag", "v1")

	write("modified.txt", "new")
	write("added.txt", "added content")

	if err := os.Remove(
		filepath.Join(repo, "deleted.txt"),
	); err != nil {
		t.Fatal(err)
	}

	git("add", "-A")
	git("commit", "-m", "second")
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
		map[string]string{"baadbaan": repo},
	)
	if err != nil {
		t.Fatal(err)
	}

	if len(plans) != 1 {
		t.Fatalf("expected one plan, got %d", len(plans))
	}

	outputPath := filepath.Join(
		outputDir, "baadbaan.tar.gz",
	)

	if err := BuildComponentArchive(
		plans[0], outputPath,
	); err != nil {
		t.Fatal(err)
	}

	if err := VerifyPatchArchive(outputPath); err != nil {
		t.Fatalf("archive verification failed: %v", err)
	}

	info, err := os.Stat(outputPath)
	if err != nil {
		t.Fatal(err)
	}
	if info.Size() == 0 {
		t.Fatal("archive is empty")
	}

	if err := BuildComponentArchive(
		plans[0], outputPath,
	); err == nil {
		t.Fatal("expected existing output rejection")
	}
}
