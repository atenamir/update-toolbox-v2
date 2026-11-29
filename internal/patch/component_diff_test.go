package patch

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestGetComponentChangesPinnedCommits(t *testing.T) {
	repo := t.TempDir()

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

		path := filepath.Join(repo, name)
		if err := os.WriteFile(
			path,
			[]byte(content),
			0600,
		); err != nil {
			t.Fatal(err)
		}
	}

	git("init")
	git("config", "user.name", "Toolbox Test")
	git("config", "user.email", "test@example.com")

	write("modified.txt", "old content")
	write("deleted.txt", "delete me")

	git("add", ".")
	git("commit", "-m", "first")
	git("tag", "v1")

	write("modified.txt", "new content")
	write("added.txt", "new file")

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

	// Move v2 to a newer commit after the plan was created.
	write("added.txt", "unexpected future content")
	git("add", ".")
	git("commit", "-m", "third")
	git("tag", "-f", "v2")

	changes, err := GetComponentChanges(plans[0])
	if err != nil {
		t.Fatal(err)
	}

	if len(changes) != 3 {
		t.Fatalf("expected 3 changes, got %d", len(changes))
	}

	byPath := make(map[string]ComponentFileChange)
	for _, change := range changes {
		byPath[change.Path] = change
	}

	if byPath["added.txt"].Status != "A" {
		t.Fatal("added file not detected")
	}

	if byPath["modified.txt"].Status != "M" {
		t.Fatal("modified file not detected")
	}

	if byPath["deleted.txt"].Status != "D" {
		t.Fatal("deleted file not detected")
	}

	if byPath["deleted.txt"].SHA256 != "" {
		t.Fatal("deleted file must not have a hash")
	}

	expectedHash := CalculateSHA256([]byte("new file"))

	if byPath["added.txt"].SHA256 != expectedHash {
		t.Fatal("diff used a moved tag instead of pinned commit")
	}

	modifiedHash := CalculateSHA256([]byte("new content"))

	if byPath["modified.txt"].SHA256 != modifiedHash {
		t.Fatal("incorrect modified file hash")
	}
}
