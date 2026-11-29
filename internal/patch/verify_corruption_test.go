package patch

import (
	"os"
	"path/filepath"
	"testing"
)

func TestVerifyRejectsCorruptedGzip(t *testing.T) {
	output := filepath.Join(t.TempDir(), "corrupt.tar.gz")

	manifest := PatchManifest{
		FromVersion: "v1.0.0",
		ToVersion:   "v1.1.0",
	}

	if err := CreatePatchArchive(
		manifest,
		"",
		output,
	); err != nil {
		t.Fatal(err)
	}

	data, err := os.ReadFile(output)
	if err != nil {
		t.Fatal(err)
	}

	if len(data) < 8 {
		t.Fatal("unexpectedly small archive")
	}

	//=============== Corrupt the gzip trailer ======================
	data[len(data)-8] ^= 0xff

	if err := os.WriteFile(output, data, 0600); err != nil {
		t.Fatal(err)
	}

	if err := VerifyPatchArchive(output); err == nil {
		t.Fatal("expected corrupted gzip to fail verification")
	}
}
