package patch

import (
	"archive/tar"
	"compress/gzip"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestVerifyPatchArchive_RejectsSHA256Mismatch(t *testing.T) {
	outputPath := filepath.Join(t.TempDir(), "patch.tar.gz")

	// The manifest expects Version 2.
	expectedContent := []byte("Version 2")

	manifest := PatchManifest{
		FromVersion: "v1.0.0",
		ToVersion:   "v1.1.0",
		Files: []PatchFile{
			{
				Path:   "app/User.php",
				Status: "M",
				SHA256: CalculateSHA256(expectedContent),
			},
		},
	}

	file, err := os.Create(outputPath)
	if err != nil {
		t.Fatal(err)
	}

	gz := gzip.NewWriter(file)
	tw := tar.NewWriter(gz)

	manifestData, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}

	if err := writeTarEntry(
		tw,
		"manifest.json",
		manifestData,
	); err != nil {
		t.Fatal(err)
	}

	if err := writeTarEntry(
		tw,
		"files/app/User.php",
		[]byte("Version 3"),
	); err != nil {
		t.Fatal(err)
	}

	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}

	verifyErr := VerifyPatchArchive(outputPath)

	if verifyErr == nil {
		t.Fatal("expected SHA256 mismatch")
	}

	if !strings.Contains(
		verifyErr.Error(),
		"SHA256 mismatch",
	) {
		t.Fatalf("unexpected error: %v", verifyErr)
	}
}

func TestVerifyPatchArchive_RejectsMissingManifest(t *testing.T) {
	outputPath := filepath.Join(t.TempDir(), "missing-manifest.tar.gz")

	file, err := os.Create(outputPath)
	if err != nil {
		t.Fatal(err)
	}

	gz := gzip.NewWriter(file)
	tw := tar.NewWriter(gz)

	if err := writeTarEntry(
		tw,
		"files/app/User.php",
		[]byte("Version 2"),
	); err != nil {
		t.Fatal(err)
	}

	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}

	verifyErr := VerifyPatchArchive(outputPath)

	if verifyErr == nil {
		t.Fatal("expected missing manifest error")
	}

	if !strings.Contains(verifyErr.Error(), "manifest.json") {
		t.Fatalf("unexpected error: %v", verifyErr)
	}
}
