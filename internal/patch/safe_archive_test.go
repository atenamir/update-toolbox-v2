package patch

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCreatePatchArchiveSafe_Success(t *testing.T) {
	repoPath := t.TempDir()
	outputPath := filepath.Join(t.TempDir(), "patch.tar.gz")

	manifest := PatchManifest{
		FromVersion: "v1.0.0",
		ToVersion:   "v1.1.0",
		Files:       []PatchFile{},
	}

	err := CreatePatchArchiveSafe(
		manifest,
		repoPath,
		outputPath,
	)
	if err != nil {
		t.Fatalf("expected success, got: %v", err)
	}

	info, err := os.Stat(outputPath)
	if err != nil {
		t.Fatalf("archive not created: %v", err)
	}

	if info.Size() == 0 {
		t.Fatal("created archive is empty")
	}

	if err := VerifyPatchArchive(outputPath); err != nil {
		t.Fatalf("created archive is invalid: %v", err)
	}
}

func TestCreatePatchArchiveSafe_ExistingOutput(t *testing.T) {
	repoPath := t.TempDir()
	outputPath := filepath.Join(t.TempDir(), "existing.tar.gz")

	original := []byte("original package")

	if err := os.WriteFile(outputPath, original, 0600); err != nil {
		t.Fatal(err)
	}

	manifest := PatchManifest{
		FromVersion: "v1.0.0",
		ToVersion:   "v1.1.0",
		Files:       []PatchFile{},
	}

	err := CreatePatchArchiveSafe(
		manifest,
		repoPath,
		outputPath,
	)

	if err == nil {
		t.Fatal("expected an error for existing output")
	}

	data, readErr := os.ReadFile(outputPath)
	if readErr != nil {
		t.Fatal(readErr)
	}

	if string(data) != string(original) {
		t.Fatal("existing output was overwritten")
	}
}

func TestCreatePatchArchiveSafe_InvalidManifest(t *testing.T) {
	outputDir := t.TempDir()
	outputPath := filepath.Join(outputDir, "invalid.tar.gz")

	manifest := PatchManifest{
		FromVersion: "v1.0.0",
		ToVersion:   "v1.1.0",
		Files: []PatchFile{
			{
				Path:   "../secret.txt",
				Status: "A",
			},
		},
	}

	err := CreatePatchArchiveSafe(
		manifest,
		t.TempDir(),
		outputPath,
	)

	if err == nil {
		t.Fatal("expected invalid manifest to fail")
	}

	if _, statErr := os.Stat(outputPath); !os.IsNotExist(statErr) {
		t.Fatalf("invalid patch produced output: %v", statErr)
	}
}
