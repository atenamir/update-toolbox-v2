package patch

import (
	"archive/tar"
	"compress/gzip"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func createBundleTestRepo(t *testing.T) string {
	t.Helper()
	repo := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		output, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, output)
		}
	}
	write := func(content string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(repo, "service.txt"), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	git("init")
	git("config", "user.name", "Toolbox Test")
	git("config", "user.email", "test@example.com")
	write("old")
	git("add", ".")
	git("commit", "-m", "first")
	git("tag", "v1")
	write("new")
	git("add", ".")
	git("commit", "-m", "second")
	git("tag", "v2")
	return repo
}

func TestBuildMultiComponentPackage(t *testing.T) {
	baadbaanRepo := createBundleTestRepo(t)
	dockerRepo := createBundleTestRepo(t)
	releases := []Manifest{
		{Version: "1.0", PackageVersion: PackageVersion{Baadbaan: "v1", Technical: "1", Docker: "v1", Toolbox: "1", Discovery: "1"}},
		{Version: "1.1", PackageVersion: PackageVersion{Baadbaan: "v2", Technical: "1", Docker: "v2", Toolbox: "1", Discovery: "1"}},
	}
	outputPath := filepath.Join(t.TempDir(), "toolbox-package.tar.gz")
	repoPaths := map[string]string{"baadbaan": baadbaanRepo, "docker": dockerRepo}
	if err := BuildMultiComponentPackage(releases, repoPaths, outputPath); err != nil {
		t.Fatal(err)
	}
	if err := VerifyMultiComponentPackage(outputPath); err != nil {
		t.Fatalf("bundle verification failed: %v", err)
	}

	f, err := os.Open(outputPath)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	expected := []string{"package.json", "bundle-manifest.json", "components/baadbaan.tar.gz", "components/docker.tar.gz"}
	for _, name := range expected {
		hdr, err := tr.Next()
		if err != nil {
			t.Fatal(err)
		}
		if hdr.Name != name {
			t.Fatalf("got entry %q, want %q", hdr.Name, name)
		}
	}
	if _, err := tr.Next(); err != io.EOF {
		t.Fatalf("expected end of bundle, got %v", err)
	}
	if err := BuildMultiComponentPackage(releases, repoPaths, outputPath); err == nil {
		t.Fatal("expected existing output rejection")
	}
}
