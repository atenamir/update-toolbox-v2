package patch

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestStandaloneUsesPinnedStreamingManifest(t *testing.T) {
	repo := t.TempDir()
	archiveTestGit(t, repo, "init")
	archiveTestGit(t, repo, "config", "user.name", "Fixture")
	archiveTestGit(t, repo, "config", "user.email", "fixture@example.invalid")
	archiveTestWriteFile(t, filepath.Join(repo, "app.txt"), "old")
	archiveTestGit(t, repo, "add", ".")
	archiveTestGit(t, repo, "commit", "-m", "source")
	archiveTestGit(t, repo, "tag", "v1.0.0")
	archiveTestWriteFile(t, filepath.Join(repo, "app.txt"), "new")
	archiveTestGit(t, repo, "add", ".")
	archiveTestGit(t, repo, "commit", "-m", "target")
	archiveTestGit(t, repo, "tag", "v1.1.0")
	releases := filepath.Join(t.TempDir(), "package.json")
	archiveTestWriteFile(t, releases, `[{"version":"v1.0.0","package_version":{"baadbaan":"v1.0.0","technical":"v1.0.0","docker":"v1.0.0","toolbox":"v1.0.0","discovery":"v1.0.0"}},{"version":"v1.1.0","package_version":{"baadbaan":"v1.1.0","technical":"v1.0.0","docker":"v1.0.0","toolbox":"v1.0.0","discovery":"v1.0.0"}}]`)
	out := filepath.Join(t.TempDir(), "patch.tar.gz")
	manifest, err := CreatePatch(releases, repo, out)
	if err != nil {
		t.Fatal(err)
	}
	if manifest.FormatVersion != 2 || len(manifest.Files) != 1 || manifest.Files[0].SourceSHA256 != CalculateSHA256([]byte("old")) {
		t.Fatalf("unexpected pinned manifest: %+v", manifest)
	}
	verified, err := ReadVerifiedPatchManifest(out)
	if err != nil || len(verified.Files) != 1 || verified.Files[0] != manifest.Files[0] {
		t.Fatalf("published manifest differs: %+v %v", verified, err)
	}
}

func TestBoundedGitStderr(t *testing.T) {
	var b boundedGitStderr
	p := []byte(strings.Repeat("x", 32768))
	if n, err := b.Write(p); n != len(p) || err != nil {
		t.Fatal(n, err)
	}
	if len(b.String()) != 16384 {
		t.Fatal("stderr limit not enforced")
	}
}

// Measures Go allocations and end-to-end throughput, not child-process RSS.
func BenchmarkStreamingComponentArchive(b *testing.B) {
	repo := b.TempDir()
	run := func(args ...string) {
		b.Helper()
		if _, err := executeGitCommand(repo, args...); err != nil {
			b.Fatal(err)
		}
	}
	run("init")
	run("config", "user.name", "Fixture")
	run("config", "user.email", "fixture@example.invalid")
	if err := os.WriteFile(filepath.Join(repo, "app.bin"), []byte("old"), 0600); err != nil {
		b.Fatal(err)
	}
	run("add", ".")
	run("commit", "-m", "source")
	run("tag", "v1.0.0")
	data := make([]byte, 8<<20)
	for i := range data {
		data[i] = byte(i % 251)
	}
	if err := os.WriteFile(filepath.Join(repo, "app.bin"), data, 0600); err != nil {
		b.Fatal(err)
	}
	run("add", ".")
	run("commit", "-m", "target")
	run("tag", "v1.1.0")
	from, err := ResolveTag(repo, "v1.0.0")
	if err != nil {
		b.Fatal(err)
	}
	to, err := ResolveTag(repo, "v1.1.0")
	if err != nil {
		b.Fatal(err)
	}
	plan := ComponentRepositoryPlan{Name: "baadbaan", RepoPath: repo, FromTag: "v1.0.0", ToTag: "v1.1.0", FromCommit: from, ToCommit: to}
	out := b.TempDir()
	b.SetBytes(int64(len(data)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		path := filepath.Join(out, fmt.Sprintf("patch-%d.tar.gz", i))
		if err := BuildComponentArchive(plan, path); err != nil {
			b.Fatal(err)
		}
		if err := os.Remove(path); err != nil {
			b.Fatal(err)
		}
	}
}
