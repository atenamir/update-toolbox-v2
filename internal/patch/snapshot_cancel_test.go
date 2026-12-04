package patch

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestCancelledSnapshotDoesNotPublish(t *testing.T) {
	dir := t.TempDir()
	source := filepath.Join(dir, "input")
	if err := os.WriteFile(source, []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if path, cleanup, err := CaptureBundleSnapshotInContext(ctx, dir, source); err == nil || path != "" || cleanup != nil {
		t.Fatal("canceled capture accepted")
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 {
		t.Fatalf("temporary artifact leaked: %v %v", entries, err)
	}
}
