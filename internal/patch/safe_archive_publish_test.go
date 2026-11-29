package patch

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSafeArchiveKeepsExistingOutput(t *testing.T) {
	outputPath := filepath.Join(
		t.TempDir(),
		"existing.tar.gz",
	)

	original := []byte("original package")

	if err := os.WriteFile(outputPath, original, 0600); err != nil {
		t.Fatal(err)
	}

	manifest := PatchManifest{
		FromVersion: "v1.0.0",
		ToVersion:   "v1.1.0",
	}

	publishErr := CreatePatchArchiveSafe(
		manifest,
		t.TempDir(),
		outputPath,
	)

	if publishErr == nil {
		t.Fatal("expected publish to fail")
	}

	data, readErr := os.ReadFile(outputPath)
	if readErr != nil {
		t.Fatal(readErr)
	}

	if string(data) != string(original) {
		t.Fatal("existing output was modified")
	}

	if !strings.Contains(publishErr.Error(), "publish") {
		t.Fatalf("unexpected error: %v", publishErr)
	}
}
