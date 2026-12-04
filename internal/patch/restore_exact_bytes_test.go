package patch

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRestoreRejectsSameSizeChangeAfterVerification(t *testing.T) {
	backup := integrityTestBackup(t)
	entries := make(map[string]BackupIntegrityFile)
	if _, err := readVerifiedBackupEntries(backup, entries); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(backup, "files", "old.txt")
	if err := os.WriteFile(path, []byte("tampered"), 0600); err != nil {
		t.Fatal(err)
	}
	source, err := os.OpenRoot(filepath.Join(backup, "files"))
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	target, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer target.Close()
	if err := restoreBackupFile(source, target, "old.txt", entries["old.txt"], 0600); err == nil || !strings.Contains(err.Error(), "verified backup hash") {
		t.Fatalf("same-size tampering not rejected: %v", err)
	}
}
