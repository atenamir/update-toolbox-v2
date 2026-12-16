package patch

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/atenamir/update-toolbox-v2/internal/runtimeconfig"
	"github.com/atenamir/update-toolbox-v2/internal/selfupdate"
)

func TestBundleCarriesIndependentSignedSelfUpdate(t *testing.T) {
	repo := createBundleTestRepo(t)
	releases := []Manifest{
		{Version: "1.0.0", PackageVersion: PackageVersion{Baadbaan: "1", Technical: "1", Docker: "1", Toolbox: "v1", Discovery: "1"}},
		{Version: "1.1.0", PackageVersion: PackageVersion{Baadbaan: "1", Technical: "1", Docker: "1", Toolbox: "v2", Discovery: "1"}},
	}
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	candidate := []byte("real-target-binary-fixture")
	release := selfupdate.Release{From: "v1", To: "v2", OS: "linux", Arch: "amd64", SHA256: fmt.Sprintf("%x", sha256.Sum256(candidate))}
	signature, err := selfupdate.Sign(release, priv.Seed())
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	manifestPath := filepath.Join(dir, "release.json")
	candidatePath := filepath.Join(dir, "candidate")
	signaturePath := filepath.Join(dir, "release.sig")
	if err := os.WriteFile(manifestPath, []byte(fmt.Sprintf("{\"from\":\"%s\",\"to\":\"%s\",\"os\":\"%s\",\"arch\":\"%s\",\"sha256\":\"%s\"}\n", release.From, release.To, release.OS, release.Arch, release.SHA256)), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(candidatePath, candidate, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(signaturePath, signature, 0600); err != nil {
		t.Fatal(err)
	}
	cfg := runtimeconfig.Default()
	cfg.Target = runtimeconfig.Target{OS: "linux", Arch: "amd64"}
	cfg.BackupDir = "/tmp"
	cfg.BundlePublicKey = hex.EncodeToString(pub)
	output := filepath.Join(dir, "bundle.tar.gz")
	input := &SelfUpdateBuildInput{ManifestPath: manifestPath, CandidatePath: candidatePath, SignaturePath: signaturePath}
	if err := BuildMultiComponentPackageWithArtifactsContext(context.Background(), releases, map[string]string{"toolbox": repo}, output, cfg, nil, input); err != nil {
		t.Fatal(err)
	}
	if err := VerifyMultiComponentPackage(output); err != nil {
		t.Fatal(err)
	}
	extracted := filepath.Join(dir, "extracted")
	manifest, err := ExtractVerifiedMultiComponentPackage(output, extracted)
	if err != nil {
		t.Fatal(err)
	}
	if manifest.SelfUpdate == nil || manifest.SelfUpdate.Candidate.SHA256 != release.SHA256 {
		t.Fatal("self-update identity missing from extracted bundle")
	}
	got, err := os.ReadFile(filepath.Join(extracted, filepath.FromSlash(selfUpdateCandidatePath)))
	if err != nil || string(got) != string(candidate) {
		t.Fatalf("unexpected extracted candidate: %q %v", got, err)
	}
}

func TestBundleRejectsMismatchedSelfUpdateSignature(t *testing.T) {
	repo := createBundleTestRepo(t)
	releases := []Manifest{
		{Version: "1.0.0", PackageVersion: PackageVersion{Baadbaan: "1", Technical: "1", Docker: "1", Toolbox: "v1", Discovery: "1"}},
		{Version: "1.1.0", PackageVersion: PackageVersion{Baadbaan: "1", Technical: "1", Docker: "1", Toolbox: "v2", Discovery: "1"}},
	}
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	candidate := []byte("candidate")
	digest := sha256.Sum256(candidate)
	manifest := filepath.Join(dir, "release.json")
	if err := os.WriteFile(manifest, []byte(fmt.Sprintf("{\"from\":\"v1\",\"to\":\"v2\",\"os\":\"linux\",\"arch\":\"amd64\",\"sha256\":\"%x\"}", digest)), 0600); err != nil {
		t.Fatal(err)
	}
	candidatePath := filepath.Join(dir, "candidate")
	sigPath := filepath.Join(dir, "release.sig")
	_ = os.WriteFile(candidatePath, candidate, 0700)
	_ = os.WriteFile(sigPath, make([]byte, ed25519.SignatureSize), 0600)
	cfg := runtimeconfig.Default()
	cfg.Target = runtimeconfig.Target{OS: "linux", Arch: "amd64"}
	cfg.BackupDir = "/tmp"
	cfg.BundlePublicKey = hex.EncodeToString(pub)
	err = BuildMultiComponentPackageWithArtifactsContext(context.Background(), releases, map[string]string{"toolbox": repo}, filepath.Join(dir, "bundle.tar.gz"), cfg, nil, &SelfUpdateBuildInput{ManifestPath: manifest, CandidatePath: candidatePath, SignaturePath: sigPath})
	if err == nil {
		t.Fatal("invalid independent self-update signature accepted")
	}
}
