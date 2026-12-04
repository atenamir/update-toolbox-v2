package patch

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/atenamir/update-toolbox-v2/internal/runtimeconfig"
)

func TestSignedVendorBundleApplyAndRecover(t *testing.T) {
	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" || runtimeconfig.DetectHost().Family != "debian" {
		t.Skip("Linux amd64 Debian-family Composer transition fixture")
	}
	ctx := context.Background()
	base := t.TempDir()
	source, target, repo := filepath.Join(base, "source"), filepath.Join(base, "target"), filepath.Join(base, "repo")
	for _, root := range []string{source, target, repo} {
		if err := os.Mkdir(root, 0700); err != nil {
			t.Fatal(err)
		}
	}
	makeTree := func(root, version, name string) {
		lock := `{"packages":[{"name":"fixture/pkg","version":"` + version + `"}]}`
		archiveTestWriteFile(t, filepath.Join(root, "composer.json"), `{"require":{"fixture/pkg":"`+version+`"}}`)
		archiveTestWriteFile(t, filepath.Join(root, "composer.lock"), lock)
		archiveTestWriteFile(t, filepath.Join(root, "vendor", "composer", "installed.json"), lock)
		archiveTestWriteFile(t, filepath.Join(root, "vendor", "fixture", "pkg", "code.php"), version)
		archiveTestWriteFile(t, filepath.Join(root, "vendor", "fixture", "pkg", name), version)
	}
	makeTree(source, "1.0.0", "removed.php")
	makeTree(target, "1.1.0", "added.php")
	archiveTestWriteFile(t, filepath.Join(source, "version.txt"), "v1.0.0")
	archiveTestWriteFile(t, filepath.Join(source, ".env"), "customer-secret")
	archiveTestGit(t, repo, "init")
	archiveTestGit(t, repo, "config", "user.name", "Fixture")
	archiveTestGit(t, repo, "config", "user.email", "fixture@example.invalid")
	for i, root := range []string{source, target} {
		for _, name := range []string{"composer.json", "composer.lock"} {
			data, err := os.ReadFile(filepath.Join(root, name))
			if err != nil {
				t.Fatal(err)
			}
			archiveTestWriteFile(t, filepath.Join(repo, name), string(data))
		}
		archiveTestGit(t, repo, "add", ".")
		archiveTestGit(t, repo, "commit", "-m", "release")
		archiveTestGit(t, repo, "tag", []string{"v1.0.0", "v1.1.0"}[i])
	}
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	artifact := filepath.Join(base, "vendor-artifact")
	if err := BuildVendorArtifact(ctx, filepath.Join(source, "composer.lock"), target, artifact, private.Seed()); err != nil {
		t.Fatal(err)
	}
	releases := []Manifest{
		{Version: "1.0", PackageVersion: PackageVersion{Baadbaan: "v1.0.0", Technical: "1", Docker: "1", Toolbox: "1", Discovery: "1"}},
		{Version: "1.1", PackageVersion: PackageVersion{Baadbaan: "v1.1.0", Technical: "1", Docker: "1", Toolbox: "1", Discovery: "1"}},
	}
	cfg := runtimeconfig.Default()
	cfg.BundlePublicKey = hex.EncodeToString(public)
	cfg.RequireBundleSignature = true
	repos := map[string]string{"baadbaan": repo}
	bundle := filepath.Join(base, "bundle.tar.gz")
	if err := BuildMultiComponentPackageWithConfigContext(ctx, releases, repos, bundle, cfg); err == nil {
		t.Fatal("Composer metadata accepted without prepared artifact")
	}
	input := map[string]VendorBuildInput{"baadbaan": {SourceRoot: source, ArtifactDir: artifact}}
	if err := BuildMultiComponentPackageWithVendorConfigContext(ctx, releases, repos, bundle, cfg, input); err != nil {
		t.Fatal(err)
	}
	extracted := filepath.Join(base, "extracted")
	if _, err := ExtractVerifiedMultiComponentPackageContext(ctx, bundle, extracted, nil); err != nil {
		t.Fatal(err)
	}
	inner := filepath.Join(extracted, "components", "baadbaan.tar.gz")
	m, err := ReadVerifiedPatchManifest(inner)
	if err != nil || m.Composer == nil {
		t.Fatalf("missing Composer transition: %+v %v", m.Composer, err)
	}
	drift := filepath.Join(source, "vendor", "unknown.php")
	archiveTestWriteFile(t, drift, "customer-local")
	if _, _, err := ApplyPatchToCopy(inner, source); err == nil || !strings.Contains(err.Error(), "dependency tree differs") {
		t.Fatalf("source vendor drift accepted: %v", err)
	}
	if err := os.Remove(drift); err != nil {
		t.Fatal(err)
	}
	updated, backup, err := ApplyPatchToCopy(inner, source)
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(filepath.Dir(updated))
	defer os.RemoveAll(backup)
	read := func(root, name, want string) {
		t.Helper()
		got, err := os.ReadFile(filepath.Join(root, name))
		if err != nil || string(got) != want {
			t.Fatalf("%s: %q %v", name, got, err)
		}
	}
	read(updated, "vendor/fixture/pkg/code.php", "1.1.0")
	read(updated, "vendor/fixture/pkg/added.php", "1.1.0")
	if _, err := os.Stat(filepath.Join(updated, "vendor/fixture/pkg/removed.php")); !os.IsNotExist(err) {
		t.Fatal("removed dependency file still present")
	}
	recovered, err := RecoverPatchToCopy(updated, backup)
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(filepath.Dir(recovered))
	read(recovered, "vendor/fixture/pkg/code.php", "1.0.0")
	read(recovered, "vendor/fixture/pkg/removed.php", "1.0.0")
	read(recovered, ".env", "customer-secret")
	if _, err := os.Stat(filepath.Join(recovered, "vendor/fixture/pkg/added.php")); !os.IsNotExist(err) {
		t.Fatal("added dependency file survived rollback")
	}
}

func TestComposerTransitionCannotCrossComponentOrProtectedBoundary(t *testing.T) {
	oldHash := CalculateSHA256([]byte("old"))
	newHash := CalculateSHA256([]byte("new"))
	m := PatchManifest{
		FormatVersion: 2, FromVersion: "1.0", ToVersion: "1.1",
		Composer: &ComposerTransition{SourceTreeSHA256: oldHash, TargetTreeSHA256: newHash},
		Files:    []PatchFile{{Path: "composer.lock", Status: "M", SourceSHA256: oldHash, SHA256: newHash, SourceMode: 0644, Mode: 0644}},
	}
	part := BundleComponent{Name: "docker", FromVersion: m.FromVersion, ToVersion: m.ToVersion}
	if err := validateNestedPatchIdentity(nil, part, m, nil); err == nil {
		t.Fatal("Composer transition in Docker component accepted")
	}
	part.Name = "baadbaan"
	if err := validateNestedPatchIdentity(nil, part, m, []string{"vendor/private"}); err == nil {
		t.Fatal("Composer transition overlapping protected vendor subtree accepted")
	}
	if err := validateNestedPatchIdentity(nil, part, m, nil); err != nil {
		t.Fatal(err)
	}
}
