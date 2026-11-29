package patch

import (
	"archive/tar"
	"compress/gzip"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestApplyRejectsWrongVersion(t *testing.T) {
	installDir := t.TempDir()

	err := os.WriteFile(
		filepath.Join(installDir, "version.txt"),
		[]byte("v9.9.9"),
		0600,
	)
	if err != nil {
		t.Fatal(err)
	}

	manifest := PatchManifest{
		FromVersion: "v1.0.0",
		ToVersion:   "v1.1.0",
		Files:       []PatchFile{},
	}

	archivePath := filepath.Join(
		t.TempDir(),
		"patch.tar.gz",
	)

	if err := CreatePatchArchive(
		manifest,
		"",
		archivePath,
	); err != nil {
		t.Fatal(err)
	}

	_, _, err = ApplyPatchToCopy(
		archivePath,
		installDir,
	)

	if err == nil {
		t.Fatal("expected version mismatch error")
	}

	versionData, err := os.ReadFile(
		filepath.Join(installDir, "version.txt"),
	)
	if err != nil {
		t.Fatal(err)
	}

	if string(versionData) != "v9.9.9" {
		t.Fatal("original installation was modified")
	}
}

func TestApplyRejectsExistingAddedFile(t *testing.T) {
	installDir := t.TempDir()

	if err := os.WriteFile(
		filepath.Join(installDir, "version.txt"),
		[]byte("v1.0.0"),
		0600,
	); err != nil {
		t.Fatal(err)
	}

	//=================== A file marked A already exists ========================
	if err := os.WriteFile(
		filepath.Join(installDir, "New.php"),
		[]byte("existing"),
		0600,
	); err != nil {
		t.Fatal(err)
	}

	manifest := PatchManifest{
		FromVersion: "v1.0.0",
		ToVersion:   "v1.1.0",
		Files: []PatchFile{
			{
				Path:   "New.php",
				Status: "A",
				SHA256: CalculateSHA256([]byte("new")),
			},
		},
	}

	archivePath := filepath.Join(
		t.TempDir(),
		"patch.tar.gz",
	)

	//=============== Create a real archive with the declared file =================
	writeApplyTestArchive(
		t,
		archivePath,
		manifest,
		[]byte("new"),
	)

	_, _, err := ApplyPatchToCopy(
		archivePath,
		installDir,
	)

	if err == nil {
		t.Fatal("expected existing added file error")
	}
}

func writeApplyTestArchive(
	t *testing.T,
	archivePath string,
	manifest PatchManifest,
	content []byte,
) {
	t.Helper()

	//================ Reuse the project's archive format =====================
	file, err := os.Create(archivePath)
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
		"files/New.php",
		content,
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
}
