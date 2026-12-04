//go:build linux

package patch

import (
	"os"
	"path/filepath"
	"testing"
)

func TestPrivilegedOwnershipRoundTrip(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("requires root in disposable Linux fixture")
	}
	install := t.TempDir()
	path := filepath.Join(install, "New.php")
	if err := os.WriteFile(path, []byte("old"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(install, "version.txt"), []byte("1.0.0"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chown(path, 12345, 12346); err != nil {
		t.Fatal(err)
	}
	m := PatchManifest{FromVersion: "1.0.0", ToVersion: "1.1.0", Files: []PatchFile{
		{Path: "New.php", Status: "M", SHA256: CalculateSHA256([]byte("new"))},
	}}
	archive := filepath.Join(t.TempDir(), "patch.tar.gz")
	writeApplyTestArchive(t, archive, m, []byte("new"))
	updated, backup, err := ApplyPatchToCopy(archive, install)
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(filepath.Dir(updated))
	defer os.RemoveAll(backup)
	recovered, err := RecoverPatchToCopy(updated, backup)
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(filepath.Dir(recovered))
	for _, root := range []string{updated, recovered} {
		info, err := os.Stat(filepath.Join(root, "New.php"))
		if err != nil {
			t.Fatal(err)
		}
		if owner := readOwnership(info); owner == nil || owner.UID != 12345 || owner.GID != 12346 {
			t.Fatalf("ownership lost: %+v", owner)
		}
	}
}

func TestRecoveryRejectsPublicBackupDirectory(t *testing.T) {
	backup := integrityTestBackup(t)
	if err := os.Chmod(backup, 0755); err != nil {
		t.Fatal(err)
	}
	if copy, err := snapshotBackup(backup); err == nil {
		_ = os.RemoveAll(copy)
		t.Fatal("public backup directory accepted")
	}
}
