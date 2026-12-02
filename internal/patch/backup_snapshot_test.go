package patch

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBackupSnapshotDetachedFromOriginal(t *testing.T) {
	backup := integrityTestBackup(t)
	snapshot, err := snapshotBackup(backup)
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(snapshot)
	old := filepath.Join(snapshot, "files", "old.txt")
	before, err := os.ReadFile(old)
	if err != nil {
		t.Fatal(err)
	}
	if string(before) != "original" {
		t.Fatalf("bad snapshot data: %q", before)
	}

	// Simulate post-verification tampering of the original backup. The private
	// recovery input must remain unchanged, independently verifiable.
	if err := os.WriteFile(filepath.Join(backup, "files", "old.txt"), []byte("tampered"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := VerifyBackupIntegrity(backup); err == nil {
		t.Fatal("original tampering not detected")
	}
	if err := VerifyBackupIntegrity(snapshot); err != nil {
		t.Fatalf("snapshot unexpectedly changed: %v", err)
	}
	after, err := os.ReadFile(old)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != "original" {
		t.Fatalf("snapshot followed original mutation: %q", after)
	}
}

func TestBackupSnapshotRejectsTamperedInput(t *testing.T) {
	backup := integrityTestBackup(t)
	if err := os.WriteFile(filepath.Join(backup, "files", "old.txt"), []byte("tampered"), 0600); err != nil {
		t.Fatal(err)
	}
	snapshot, err := snapshotBackup(backup)
	if err == nil {
		os.RemoveAll(snapshot)
		t.Fatal("expected invalid snapshot")
	}
	if !strings.Contains(err.Error(), "verify private recovery snapshot") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestBackupSnapshotRejectsSymlink(t *testing.T) {
	backup := integrityTestBackup(t)
	original := filepath.Join(backup, "files", "old.txt")
	if err := os.Remove(original); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(backup, "manifest.json"), original); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	snapshot, err := snapshotBackup(backup)
	if err == nil {
		os.RemoveAll(snapshot)
		t.Fatal("expected symlink snapshot rejection")
	}
}

func TestBackupSnapshotDoesNotModifyOriginal(t *testing.T) {
	backup := integrityTestBackup(t)
	snapshot, err := snapshotBackup(backup)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(snapshot); err != nil {
		t.Fatal(err)
	}
	if err := VerifyBackupIntegrity(backup); err != nil {
		t.Fatalf("original backup damaged: %v", err)
	}
}
