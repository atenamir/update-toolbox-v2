package patch

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCaptureBundleSnapshotSurvivesSourceReplacement(t *testing.T) {
	source := filepath.Join(t.TempDir(), "bundle.tar.gz")
	if err := os.WriteFile(source, []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	snapshot, cleanup, err := CaptureBundleSnapshot(source)
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	if err := os.WriteFile(source, []byte("replacement"), 0600); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(snapshot)
	if err != nil || string(got) != "original" {
		t.Fatalf("private snapshot changed: %q, %v", got, err)
	}
	cleanup()
	if _, err := os.Stat(snapshot); !os.IsNotExist(err) {
		t.Fatalf("snapshot cleanup failed: %v", err)
	}
}
