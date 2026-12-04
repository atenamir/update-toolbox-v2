package patch

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestComposerChangeFailsClosedInGitOnlyPatchFormat(t *testing.T) {
	for _, path := range []string{"composer.lock", "composer.json", "baadbaan_new/Composer.lock", "services/technical-risk-micro-service/composer.json"} {
		for _, action := range []string{"A", "M", "D"} {
			file := PatchFile{Path: path, Status: action}
			if action != "D" {
				file.SHA256 = CalculateSHA256([]byte("fixture"))
			}
			m := PatchManifest{FromVersion: "1.0.0", ToVersion: "1.1.0", Files: []PatchFile{file}}
			if err := ValidatePatchManifest(m); err == nil || !strings.Contains(err.Error(), "offline vendor artifact") {
				t.Fatalf("unsupported dependency change accepted: %s %s: %v", action, path, err)
			}
		}
	}
	// A similarly named application source file is not dependency metadata.
	if err := ValidateChangedFiles([]ChangedFile{{Path: "docs/composer.json.example", Status: "A"}}); err != nil {
		t.Fatal(err)
	}
}

func TestComposerLockChangeCannotSilentlyGenerateComponentPatch(t *testing.T) {
	repo := t.TempDir()
	archiveTestGit(t, repo, "init")
	archiveTestGit(t, repo, "config", "user.name", "Fixture")
	archiveTestGit(t, repo, "config", "user.email", "fixture@example.invalid")
	archiveTestWriteFile(t, filepath.Join(repo, "composer.lock"), "{}")
	archiveTestGit(t, repo, "add", ".")
	archiveTestGit(t, repo, "commit", "-m", "source")
	archiveTestGit(t, repo, "tag", "v1.0.0")
	archiveTestWriteFile(t, filepath.Join(repo, "composer.lock"), "{\"packages\":[]}")
	archiveTestGit(t, repo, "add", ".")
	archiveTestGit(t, repo, "commit", "-m", "target")
	archiveTestGit(t, repo, "tag", "v1.1.0")
	from, err := ResolveTag(repo, "v1.0.0")
	if err != nil {
		t.Fatal(err)
	}
	to, err := ResolveTag(repo, "v1.1.0")
	if err != nil {
		t.Fatal(err)
	}
	plan := ComponentRepositoryPlan{Name: "baadbaan", RepoPath: repo, FromTag: "v1.0.0", ToTag: "v1.1.0", FromCommit: from, ToCommit: to}
	if _, err := GetComponentChanges(plan); err == nil || !strings.Contains(err.Error(), "offline vendor artifact") {
		t.Fatalf("dependency metadata was not rejected: %v", err)
	}
}
