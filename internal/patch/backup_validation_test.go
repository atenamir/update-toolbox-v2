package patch

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCreateBackupFiles(t *testing.T) {
	installDir := t.TempDir()

	appDir := filepath.Join(installDir, "app")
	if err := os.MkdirAll(appDir, 0755); err != nil {
		t.Fatal(err)
	}

	files := map[string]string{
		"User.php":       "Version 1",
		"OldService.php": "Old Service",
	}

	for name, content := range files {
		if err := os.WriteFile(
			filepath.Join(appDir, name),
			[]byte(content),
			0600,
		); err != nil {
			t.Fatal(err)
		}
	}

	manifest := PatchManifest{
		FromVersion: "v1.0.0",
		ToVersion:   "v1.1.0",
		Files: []PatchFile{
			{
				Path:   "app/User.php",
				Status: "M",
				SHA256: CalculateSHA256([]byte("Version 2")),
			},
			{
				Path:   "app/OldService.php",
				Status: "D",
			},
			{
				Path:   "app/NewService.php",
				Status: "A",
				SHA256: CalculateSHA256([]byte("New Service")),
			},
		},
	}

	backupDir, err := CreateBackup(manifest, installDir)
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(backupDir)

	for name, expected := range files {
		data, err := os.ReadFile(
			filepath.Join(backupDir, "files", "app", name),
		)
		if err != nil {
			t.Fatal(err)
		}
		if string(data) != expected {
			t.Fatalf("incorrect backup for %s", name)
		}
	}

	if _, err := os.Stat(filepath.Join(
		backupDir, "files", "app", "NewService.php",
	)); !os.IsNotExist(err) {
		t.Fatal("newly added file must not be backed up")
	}

	if _, err := os.Stat(filepath.Join(
		backupDir, "manifest.json",
	)); err != nil {
		t.Fatal(err)
	}
}

func TestCreateBackupRejectsInvalidManifest(t *testing.T) {
	manifest := PatchManifest{
		FromVersion: "v1.0.0",
		ToVersion:   "v1.1.0",
		Files: []PatchFile{
			{Path: "../secret.txt", Status: "D"},
		},
	}

	if _, err := CreateBackup(manifest, t.TempDir()); err == nil {
		t.Fatal("expected invalid path error")
	}
}

func TestCreateBackupRejectsMissingSource(t *testing.T) {
	manifest := PatchManifest{
		FromVersion: "v1.0.0",
		ToVersion:   "v1.1.0",
		Files: []PatchFile{
			{Path: "app/Missing.php", Status: "D"},
		},
	}

	if _, err := CreateBackup(manifest, t.TempDir()); err == nil {
		t.Fatal("expected missing source file error")
	}
}
