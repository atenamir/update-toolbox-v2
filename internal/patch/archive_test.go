package patch

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func archiveTestGit(t *testing.T, repo string, args ...string) {
	t.Helper()

	cmd := exec.Command("git", args...)
	cmd.Dir = repo

	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, output)
	}
}

func archiveTestWriteFile(t *testing.T, filename, content string) {
	t.Helper()

	if err := os.MkdirAll(filepath.Dir(filename), 0755); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filename, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
}

func TestCreatePatchArchiveWithFiles(t *testing.T) {
	repoPath := t.TempDir()

	archiveTestGit(t, repoPath, "init")
	archiveTestGit(t, repoPath, "config", "user.name", "Test User")
	archiveTestGit(t, repoPath, "config", "user.email", "test@example.com")

	// Source version.
	archiveTestWriteFile(
		t,
		filepath.Join(repoPath, "app", "User.php"),
		"Version 1",
	)
	archiveTestWriteFile(
		t,
		filepath.Join(repoPath, "app", "OldService.php"),
		"Old Service",
	)

	archiveTestGit(t, repoPath, "add", ".")
	archiveTestGit(t, repoPath, "commit", "-m", "Version 1")
	archiveTestGit(t, repoPath, "tag", "v1.0.0")

	// Target version.
	archiveTestWriteFile(
		t,
		filepath.Join(repoPath, "app", "User.php"),
		"Version 2",
	)
	archiveTestWriteFile(
		t,
		filepath.Join(repoPath, "app", "NewService.php"),
		"New Service",
	)

	if err := os.Remove(
		filepath.Join(repoPath, "app", "OldService.php"),
	); err != nil {
		t.Fatal(err)
	}

	archiveTestGit(t, repoPath, "add", "-A")
	archiveTestGit(t, repoPath, "commit", "-m", "Version 2")
	archiveTestGit(t, repoPath, "tag", "v1.1.0")

	changedFiles, err := GetChangedFiles(
		repoPath,
		"v1.0.0",
		"v1.1.0",
	)
	if err != nil {
		t.Fatal(err)
	}

	if len(changedFiles) != 3 {
		t.Fatalf(
			"expected 3 changed files, got %d",
			len(changedFiles),
		)
	}

	manifest, err := BuildPatchManifestWithHashes(
		repoPath,
		"v1.0.0",
		"v1.1.0",
		changedFiles,
	)
	if err != nil {
		t.Fatal(err)
	}

	outputPath := filepath.Join(t.TempDir(), "patch.tar.gz")

	if err := CreatePatchArchive(
		manifest,
		repoPath,
		outputPath,
	); err != nil {
		t.Fatalf("create archive failed: %v", err)
	}

	verified, err := ReadVerifiedPatchManifest(outputPath)
	if err != nil {
		t.Fatalf("verify archive failed: %v", err)
	}

	if verified.FromVersion != "v1.0.0" ||
		verified.ToVersion != "v1.1.0" {
		t.Fatalf(
			"unexpected versions: %s -> %s",
			verified.FromVersion,
			verified.ToVersion,
		)
	}

	if len(verified.Files) != 3 {
		t.Fatalf(
			"expected 3 manifest files, got %d",
			len(verified.Files),
		)
	}

	statuses := make(map[string]string)
	for _, file := range verified.Files {
		statuses[file.Path] = file.Status

		if file.Status == "A" || file.Status == "M" {
			if len(file.SHA256) != 64 {
				t.Fatalf("missing SHA256 for %s", file.Path)
			}
		}

		if file.Status == "D" && file.SHA256 != "" {
			t.Fatalf("deleted file has SHA256: %s", file.Path)
		}
	}

	if statuses["app/NewService.php"] != "A" ||
		statuses["app/User.php"] != "M" ||
		statuses["app/OldService.php"] != "D" {
		t.Fatalf("unexpected file statuses: %v", statuses)
	}
}
