package patch

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestPathTransitionRoundTrip(t *testing.T) {
	for _, reverse := range []bool{false, true} {
		name := "file-to-dir"
		oldPath, newPath := "config", "config/nested/settings.json"
		if reverse {
			name = "dir-to-file"
			oldPath, newPath = newPath, oldPath
		}
		t.Run(name, func(t *testing.T) {
			repo := t.TempDir()
			archiveTestGit(t, repo, "init")
			archiveTestGit(t, repo, "config", "user.name", "Fixture")
			archiveTestGit(t, repo, "config", "user.email", "fixture@example.invalid")
			archiveTestWriteFile(t, filepath.Join(repo, oldPath), "source")
			archiveTestGit(t, repo, "add", ".")
			archiveTestGit(t, repo, "commit", "-m", "source")
			archiveTestGit(t, repo, "tag", "v1.0.0")
			// Remove only the test fixture's transition tree.
			if err := os.RemoveAll(filepath.Join(repo, "config")); err != nil {
				t.Fatal(err)
			}
			archiveTestWriteFile(t, filepath.Join(repo, newPath), "target")
			archiveTestGit(t, repo, "add", "-A")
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
			archive := filepath.Join(t.TempDir(), "patch.tar.gz")
			if err := BuildComponentArchive(ComponentRepositoryPlan{Name: "baadbaan", RepoPath: repo, FromTag: "v1.0.0", ToTag: "v1.1.0", FromCommit: from, ToCommit: to}, archive); err != nil {
				t.Fatal(err)
			}
			install := t.TempDir()
			archiveTestWriteFile(t, filepath.Join(install, "version.txt"), "v1.0.0")
			archiveTestWriteFile(t, filepath.Join(install, oldPath), "source")
			archiveTestWriteFile(t, filepath.Join(install, "unrelated.txt"), "preserve")
			if reverse {
				if runtime.GOOS == "linux" {
					if err := os.Chmod(filepath.Join(install, "config"), 0750); err != nil {
						t.Fatal(err)
					}
				}
				unknown := filepath.Join(install, "config", "customer.txt")
				archiveTestWriteFile(t, unknown, "customer")
				if _, _, err := ApplyPatchToCopy(archive, install); err == nil || !strings.Contains(err.Error(), "untracked") {
					t.Fatalf("unknown data not rejected: %v", err)
				}
				if err := os.Remove(unknown); err != nil {
					t.Fatal(err)
				}
			}
			updated, backup, err := ApplyPatchToCopy(archive, install)
			if err != nil {
				t.Fatal(err)
			}
			defer os.RemoveAll(filepath.Dir(updated))
			defer os.RemoveAll(backup)
			got, err := os.ReadFile(filepath.Join(updated, newPath))
			if err != nil || string(got) != "target" {
				t.Fatalf("target %q %v", got, err)
			}
			recovered, err := RecoverPatchToCopy(updated, backup)
			if err != nil {
				t.Fatal(err)
			}
			defer os.RemoveAll(filepath.Dir(recovered))
			got, err = os.ReadFile(filepath.Join(recovered, oldPath))
			if err != nil || string(got) != "source" {
				t.Fatalf("source %q %v", got, err)
			}
			if reverse && runtime.GOOS == "linux" {
				info, err := os.Stat(filepath.Join(recovered, "config"))
				if err != nil || info.Mode().Perm() != 0750 {
					t.Fatalf("directory mode was not restored: %v %v", info, err)
				}
			}
			got, err = os.ReadFile(filepath.Join(recovered, "unrelated.txt"))
			if err != nil || string(got) != "preserve" {
				t.Fatalf("unrelated %q %v", got, err)
			}
		})
	}
}

func TestRejectExistingCaseAliasBeforeApply(t *testing.T) {
	install := t.TempDir()
	archiveTestWriteFile(t, filepath.Join(install, "version.txt"), "1.0.0")
	archiveTestWriteFile(t, filepath.Join(install, "new.php"), "customer")
	m := PatchManifest{FromVersion: "1.0.0", ToVersion: "1.1.0", Files: []PatchFile{{Path: "New.php", Status: "A", SHA256: CalculateSHA256([]byte("new"))}}}
	archive := filepath.Join(t.TempDir(), "patch.tar.gz")
	writeApplyTestArchive(t, archive, m, []byte("new"))
	if _, _, err := ApplyPatchToCopy(archive, install); err == nil || !strings.Contains(err.Error(), "case collision") {
		t.Fatalf("case alias was not rejected: %v", err)
	}
}
