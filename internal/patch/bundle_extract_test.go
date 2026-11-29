package patch

import (
	"os"
	"path/filepath"
	"testing"
)

func TestExtractVerifiedMultiComponentPackage(t *testing.T) {
	baadbaanRepo := createBundleTestRepo(t)
	dockerRepo := createBundleTestRepo(t)

	releases := []Manifest{
		{
			Version: "1.0",
			PackageVersion: PackageVersion{
				Baadbaan:  "v1",
				Technical: "1",
				Docker:    "v1",
				Toolbox:   "1",
				Discovery: "1",
			},
		},
		{
			Version: "1.1",
			PackageVersion: PackageVersion{
				Baadbaan:  "v2",
				Technical: "1",
				Docker:    "v2",
				Toolbox:   "1",
				Discovery: "1",
			},
		},
	}

	root := t.TempDir()
	bundlePath := filepath.Join(root, "package.tar.gz")
	extractPath := filepath.Join(root, "extracted")

	err := BuildMultiComponentPackage(
		releases,
		map[string]string{
			"baadbaan": baadbaanRepo,
			"docker":   dockerRepo,
		},
		bundlePath,
	)
	if err != nil {
		t.Fatal(err)
	}

	manifest, err := ExtractVerifiedMultiComponentPackage(
		bundlePath, extractPath,
	)
	if err != nil {
		t.Fatal(err)
	}

	if manifest.FromVersion != "1.0" ||
		manifest.ToVersion != "1.1" {
		t.Fatalf("unexpected bundle versions: %+v", manifest)
	}

	if len(manifest.Components) != 2 {
		t.Fatalf(
			"expected 2 components, got %d",
			len(manifest.Components),
		)
	}

	expectedFiles := []string{
		"package.json",
		"bundle-manifest.json",
		"components/baadbaan.tar.gz",
		"components/docker.tar.gz",
	}

	for _, name := range expectedFiles {
		path := filepath.Join(extractPath, filepath.FromSlash(name))

		if _, err := os.Stat(path); err != nil {
			t.Fatalf("missing extracted file %q: %v", name, err)
		}
	}

	// Must not overwrite a previously extracted package.
	if _, err := ExtractVerifiedMultiComponentPackage(
		bundlePath, extractPath,
	); err == nil {
		t.Fatal("expected existing destination rejection")
	}
}

func TestExtractVerifiedMultiComponentPackageInvalidInput(t *testing.T) {
	root := t.TempDir()
	bundlePath := filepath.Join(root, "broken.tar.gz")
	extractPath := filepath.Join(root, "extracted")

	if err := os.WriteFile(
		bundlePath,
		[]byte("not a gzip archive"),
		0600,
	); err != nil {
		t.Fatal(err)
	}

	if _, err := ExtractVerifiedMultiComponentPackage(
		bundlePath, extractPath,
	); err == nil {
		t.Fatal("expected invalid bundle error")
	}

	if _, err := os.Stat(extractPath); !os.IsNotExist(err) {
		t.Fatal("invalid bundle published a destination")
	}
}
