package servicebackup

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestDurableOperationSnapshotAndCompletion(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux directory sync")
	}
	r, _ := fixture(t, "baadbaan")
	r.DatabaseDump.Database = "lab_source"
	meta, err := json.Marshal(map[string]any{"format_version": 1, "sha256": r.DatabaseDump.SHA256, "size": r.DatabaseDump.Size, "database": r.DatabaseDump.Database})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(r.DatabaseDump.Directory, "integrity.json"), meta, 0600); err != nil {
		t.Fatal(err)
	}
	parent, err := os.MkdirTemp(".", ".durable-service-test-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(parent)
	parent, err = filepath.Abs(parent)
	if err != nil {
		t.Fatal(err)
	}
	empty := filepath.Join(r.StorageApp, "empty-dir")
	if err := os.Mkdir(empty, 0750); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(empty, 0750); err != nil {
		t.Fatal(err)
	}
	executable := filepath.Join(r.StorageApp, "script.sh")
	if err := os.WriteFile(executable, []byte("fixture"), 0750); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(executable, 0750); err != nil {
		t.Fatal(err)
	}
	dir, err := CreateDurable(context.Background(), r, parent, "operation-123", "1.0.0")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := VerifyOperationSnapshot(dir, "operation-123", "baadbaan", "1.0.0", "lab_source"); err != nil {
		t.Fatal(err)
	}
	if _, err := VerifyOperationSnapshot(dir, "other-operation", "baadbaan", "1.0.0", "lab_source"); err == nil {
		t.Fatal("wrong operation accepted")
	}
	if _, err := CreateDurable(context.Background(), r, parent, "operation-123", "1.0.0"); err == nil {
		t.Fatal("existing snapshot overwritten")
	}
	restored, err := RestoreStorageToCopy(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(filepath.Dir(filepath.Dir(restored)))
	for _, name := range []string{"empty-dir", "script.sh"} {
		info, err := os.Stat(filepath.Join(restored, name))
		if err != nil || info.Mode().Perm() != 0750 {
			t.Fatalf("storage metadata not restored for %s: %v %v", name, info, err)
		}
	}
	if err := os.Chmod(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if _, err := Verify(dir); err == nil {
		t.Fatal("public durable snapshot accepted")
	}
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, "complete.sha256")); err != nil {
		t.Fatal(err)
	}
	if _, err := Verify(dir); err == nil {
		t.Fatal("incomplete snapshot accepted")
	}
}
