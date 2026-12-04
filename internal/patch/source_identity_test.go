package patch

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestVersionedPatchRejectsDriftBeforeBackup(t *testing.T) {
	install := t.TempDir()
	if err := os.WriteFile(filepath.Join(install, "version.txt"), []byte("v1.0.0\n"), 0600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(install, "New.php")
	if err := os.WriteFile(path, []byte("customer-local"), 0600); err != nil {
		t.Fatal(err)
	}
	file := PatchFile{Path: "New.php", Status: "M", SHA256: CalculateSHA256([]byte("new")), Mode: 0644, SourceSHA256: CalculateSHA256([]byte("old")), SourceMode: 0644}
	manifest := PatchManifest{FormatVersion: 2, FromVersion: "v1.0.0", ToVersion: "v1.1.0", Files: []PatchFile{file}}
	archive := filepath.Join(t.TempDir(), "patch.tar.gz")
	writeApplyTestArchive(t, archive, manifest, []byte("new"))
	updated, backup, err := ApplyPatchToCopy(archive, install)
	if err == nil || !strings.Contains(err.Error(), "source file drift") || updated != "" || backup != "" {
		t.Fatalf("drift reached apply: %q %q %v", updated, backup, err)
	}
	got, err := os.ReadFile(path)
	if err != nil || string(got) != "customer-local" {
		t.Fatalf("customer data changed: %q %v", got, err)
	}
	if err := os.WriteFile(path, []byte("old"), 0600); err != nil {
		t.Fatal(err)
	}
	updated, backup, err = ApplyPatchToCopy(archive, install)
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(filepath.Dir(updated))
	defer os.RemoveAll(backup)
	if err := VerifyBackupIntegrity(backup); err != nil {
		t.Fatal(err)
	}
}

func TestVersionedManifestRejectsMissingSourceIdentity(t *testing.T) {
	for _, status := range []string{"M", "D"} {
		file := PatchFile{Path: "old.txt", Status: status}
		if status == "M" {
			file.SHA256 = CalculateSHA256([]byte("new"))
			file.Mode = 0644
		}
		m := PatchManifest{FormatVersion: 2, FromVersion: "1.0.0", ToVersion: "1.1.0", Files: []PatchFile{file}}
		if ValidatePatchManifest(m) == nil {
			t.Fatalf("missing source identity accepted for %s", status)
		}
	}
}

func TestVersionedBackupRejectsDriftOnDeletedFile(t *testing.T) {
	install := t.TempDir()
	if err := os.WriteFile(filepath.Join(install, "old.txt"), []byte("local"), 0600); err != nil {
		t.Fatal(err)
	}
	m := PatchManifest{FormatVersion: 2, FromVersion: "1.0.0", ToVersion: "1.1.0", Files: []PatchFile{
		{Path: "old.txt", Status: "D", SourceSHA256: CalculateSHA256([]byte("original")), SourceMode: 0644},
	}}
	if backup, err := CreateBackup(m, install); err == nil {
		_ = os.RemoveAll(backup)
		t.Fatal("backup accepted drifted deletion")
	}
}
