package patch

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/atenamir/update-toolbox-v2/internal/runtimeconfig"
)

func TestConfiguredProtectedPathsBuildAndVerify(t *testing.T) {
	repo := t.TempDir()
	archiveTestGit(t, repo, "init")
	archiveTestGit(t, repo, "config", "user.name", "Fixture")
	archiveTestGit(t, repo, "config", "user.email", "fixture@example.invalid")
	archiveTestWriteFile(t, filepath.Join(repo, "customer", "custom.json"), "old")
	archiveTestWriteFile(t, filepath.Join(repo, "app.txt"), "old")
	archiveTestGit(t, repo, "add", ".")
	archiveTestGit(t, repo, "commit", "-m", "source")
	archiveTestGit(t, repo, "tag", "v1.0.0")
	archiveTestWriteFile(t, filepath.Join(repo, "customer", "custom.json"), "new")
	archiveTestWriteFile(t, filepath.Join(repo, "app.txt"), "new")
	archiveTestGit(t, repo, "add", ".")
	archiveTestGit(t, repo, "commit", "-m", "target")
	archiveTestGit(t, repo, "tag", "v1.1.0")

	cfg := runtimeconfig.Default()
	cfg.ProtectedPaths = map[string][]string{"baadbaan": {"customer"}}
	releases := []Manifest{
		{Version: "1.0.0", PackageVersion: PackageVersion{Baadbaan: "v1.0.0", Technical: "1", Docker: "1", Toolbox: "1", Discovery: "1"}},
		{Version: "1.1.0", PackageVersion: PackageVersion{Baadbaan: "v1.1.0", Technical: "1", Docker: "1", Toolbox: "1", Discovery: "1"}},
	}
	repos := map[string]string{"baadbaan": repo}
	out := filepath.Join(t.TempDir(), "safe.tar.gz")
	if err := BuildMultiComponentPackageWithConfig(releases, repos, out, cfg); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "extract")
	if _, err := ExtractVerifiedMultiComponentPackageWithPolicy(out, dir, cfg.ProtectedPaths); err != nil {
		t.Fatal(err)
	}
	manifest, err := ReadVerifiedPatchManifest(filepath.Join(dir, "components", "baadbaan.tar.gz"))
	if err != nil {
		t.Fatal(err)
	}
	if len(manifest.Files) != 1 || manifest.Files[0].Path != "app.txt" {
		t.Fatalf("configured path leaked: %+v", manifest.Files)
	}
	unfiltered := filepath.Join(t.TempDir(), "unfiltered.tar.gz")
	if err := BuildMultiComponentPackageForTarget(releases, repos, unfiltered, &cfg.Target); err != nil {
		t.Fatal(err)
	}
	if VerifyMultiComponentPackageWithPolicy(unfiltered, cfg.ProtectedPaths) == nil {
		t.Fatal("configured protected path accepted")
	}
	refused := filepath.Join(t.TempDir(), "must-not-publish")
	if _, err := ExtractVerifiedMultiComponentPackageWithPolicy(unfiltered, refused, cfg.ProtectedPaths); err == nil {
		t.Fatal("configured protected path extracted")
	}
	if _, err := os.Lstat(refused); !os.IsNotExist(err) {
		t.Fatalf("rejected destination published: %v", err)
	}
}

func TestStandaloneApplyRejectsOperatorProtectedPath(t *testing.T) {
	install := t.TempDir()
	archive := filepath.Join(t.TempDir(), "patch.tar.gz")
	manifest := PatchManifest{FromVersion: "1.0.0", ToVersion: "1.1.0", Files: []PatchFile{
		{Path: "New.php", Status: "A", SHA256: CalculateSHA256([]byte("new"))},
	}}
	writeApplyTestArchive(t, archive, manifest, []byte("new"))
	if err := VerifyPatchArchiveWithPolicy(archive, []string{"new.php"}); err == nil {
		t.Fatal("configured protection bypassed by verify")
	}
	if updated, backup, err := ApplyPatchToCopyWithPolicy(archive, install, []string{"New.php"}); err == nil || updated != "" || backup != "" {
		t.Fatalf("configured protection bypassed by apply: %q %q %v", updated, backup, err)
	}
}
