package patch

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRecoverPatchToCopy(t *testing.T) {
	installDir := t.TempDir()
	appDir := filepath.Join(installDir, "app")

	if err := os.MkdirAll(appDir, 0755); err != nil {
		t.Fatal(err)
	}

	write := func(name, content string) {
		t.Helper()
		if err := os.WriteFile(
			filepath.Join(installDir, name),
			[]byte(content),
			0600,
		); err != nil {
			t.Fatal(err)
		}
	}

	//=============== Original installation ==============
	write("version.txt", "v1.0.0")
	write("app/User.php", "Version 1")
	write("app/OldService.php", "Old Service")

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
				Path:   "app/NewService.php",
				Status: "A",
				SHA256: CalculateSHA256([]byte("New Service")),
			},
			{
				Path:   "app/OldService.php",
				Status: "D",
			},
		},
	}

	backupDir, err := CreateBackup(manifest, installDir)
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(backupDir)

	//================ Simulate a successfully applied patch ==================
	write("app/User.php", "Version 2")
	write("app/NewService.php", "New Service")
	write("version.txt", "v1.1.0")

	if err := os.Remove(
		filepath.Join(appDir, "OldService.php"),
	); err != nil {
		t.Fatal(err)
	}

	recoveredDir, err := RecoverPatchToCopy(
		installDir, backupDir,
	)
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(filepath.Dir(recoveredDir))

	check := func(name, expected string) {
		t.Helper()
		data, err := os.ReadFile(
			filepath.Join(recoveredDir, name),
		)
		if err != nil {
			t.Fatal(err)
		}
		if string(data) != expected {
			t.Fatalf(
				"%s: got %q, want %q",
				name, data, expected,
			)
		}
	}

	check("version.txt", "v1.0.0\n")
	check("app/User.php", "Version 1")
	check("app/OldService.php", "Old Service")

	if _, err := os.Stat(filepath.Join(
		recoveredDir, "app", "NewService.php",
	)); !os.IsNotExist(err) {
		t.Fatal("added file was not removed")
	}

	//=============== The updated installation must remain unchanged =====================
	data, err := os.ReadFile(
		filepath.Join(installDir, "app", "User.php"),
	)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "Version 2" {
		t.Fatal("original updated installation was modified")
	}
}

func TestRecoverRejectsInvalidBackup(t *testing.T) {
	installDir := t.TempDir()
	backupDir := t.TempDir()

	if err := os.WriteFile(
		filepath.Join(installDir, "version.txt"),
		[]byte("v1.1.0"),
		0600,
	); err != nil {
		t.Fatal(err)
	}

	//=================== No manifest.json exists in the backup directory ==================
	if _, err := RecoverPatchToCopy(
		installDir, backupDir,
	); err == nil {
		t.Fatal("expected invalid backup error")
	}
}
