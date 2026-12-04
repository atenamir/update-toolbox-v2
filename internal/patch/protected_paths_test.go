package patch

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestProtectedPathsRejectedAcrossPatchOperations(t *testing.T) {
	for _, path := range []string{
		".env", ".ENV", "services/technical/.env", "vmanager.json",
		"baadbaan_new/vmanager.json", "bootstrap/cache/config.php",
		"bootstrap/cache/packages.php", "bootstrap/cache/services.php",
		"services/technical/bootstrap/cache/CONFIG.PHP", ".env.",
		".git/config", "nested/.GIT/hooks/pre-commit",
	} {
		for _, status := range []string{"A", "M", "D"} {
			item := PatchFile{Path: path, Status: status}
			if status != "D" {
				item.SHA256 = CalculateSHA256([]byte("fixture"))
			}
			m := PatchManifest{FromVersion: "1.0.0", ToVersion: "1.1.0", Files: []PatchFile{item}}
			if ValidatePatchManifest(m) == nil {
				t.Errorf("protected %s operation on %s accepted", status, path)
			}
		}
	}
}

func TestProtectedPathsExcludedFromPinnedComponentDiff(t *testing.T) {
	repo := t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
		return string(out)
	}
	write := func(name, value string) {
		t.Helper()
		dst := filepath.Join(repo, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(dst), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(dst, []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	git("init")
	git("config", "user.name", "Fixture")
	git("config", "user.email", "fixture@example.invalid")
	write(".env", "old fixture")
	write("vmanager.json", "{}")
	write("bootstrap/cache/config.php", "old")
	write("app.txt", "old")
	git("add", ".")
	git("commit", "-m", "source")
	git("tag", "v1.0.0")
	write(".env", "new fixture")
	write("bootstrap/cache/config.php", "new")
	write("app.txt", "new")
	if err := os.Remove(filepath.Join(repo, "vmanager.json")); err != nil {
		t.Fatal(err)
	}
	git("add", "-A")
	git("commit", "-m", "target")
	git("tag", "v1.1.0")
	from, err := ResolveTag(repo, "v1.0.0")
	if err != nil {
		t.Fatal(err)
	}
	to, err := ResolveTag(repo, "v1.1.0")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"baadbaan", "technical", "docker", "toolbox", "discovery"} {
		plan := ComponentRepositoryPlan{Name: name, RepoPath: repo, FromTag: "v1.0.0", ToTag: "v1.1.0", FromCommit: from, ToCommit: to}
		changes, err := GetComponentChanges(plan)
		if err != nil {
			t.Fatal(err)
		}
		if len(changes) != 1 || changes[0].Path != "app.txt" {
			t.Fatalf("%s: protected paths leaked into diff: %+v", name, changes)
		}
	}
}

func TestRejectAmbiguousPatchAliases(t *testing.T) {
	for _, path := range []string{"app.txt.", "dir /file", "NUL.txt", "folder/COM1", "folder/file?"} {
		if validPatchPath(path) {
			t.Errorf("ambiguous path accepted: %s", path)
		}
	}
	if ValidateChangedFiles([]ChangedFile{{Path: "App.txt", Status: "A"}, {Path: "app.txt", Status: "M"}}) == nil {
		t.Fatal("case-colliding paths accepted")
	}
}
