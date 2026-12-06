package dbbackup

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestImportCleanupUsesExactLabelAndID(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux fake Docker fixture")
	}
	dir := t.TempDir()
	docker := filepath.Join(dir, "docker")
	state := filepath.Join(dir, "active")
	id := strings.Repeat("a", 64)
	if err := os.WriteFile(state, []byte(id), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FIXTURE_IMPORT_STATE", state)
	t.Setenv("FIXTURE_IMPORT_ID", id)
	script := "#!/bin/sh\ncase \"$2\" in\nls) [ \"$6\" = 'label=io.update-toolbox.import=fixture' ] || exit 9; if [ -f \"$FIXTURE_IMPORT_STATE\" ]; then cat \"$FIXTURE_IMPORT_STATE\"; fi ;;\nrm) [ \"$3\" = '-f' ] && [ \"$4\" = \"$FIXTURE_IMPORT_ID\" ] || exit 8; rm -- \"$FIXTURE_IMPORT_STATE\" ;;\n*) exit 7 ;;\nesac\n"
	if err := os.WriteFile(docker, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	if err := cleanupImportContainer(context.Background(), docker, "io.update-toolbox.import=fixture"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(state); !os.IsNotExist(err) {
		t.Fatal("owned import not removed")
	}
	if err := os.WriteFile(state, []byte("not-an-id"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := cleanupImportContainer(context.Background(), docker, "io.update-toolbox.import=fixture"); err == nil {
		t.Fatal("invalid container ID accepted")
	}
}
