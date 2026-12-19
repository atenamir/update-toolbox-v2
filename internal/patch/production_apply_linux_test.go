//go:build linux

package patch

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/atenamir/update-toolbox-v2/internal/runtimeconfig"
)

func TestProductionPatchApplyAndRecoveryRoundTrip(t *testing.T) {
	install := persistentPatchTestDir(t, ".production-install-")
	versionPath := filepath.Join(install, "version.txt")
	filePath := filepath.Join(install, "New.php")
	if err := os.WriteFile(versionPath, []byte("v1.0.0\n"), 0640); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filePath, []byte("old"), 0644); err != nil {
		t.Fatal(err)
	}
	target := runtimeconfig.Target{OS: "linux", Arch: runtime.GOARCH}
	manifest := PatchManifest{
		FormatVersion: 2,
		FromVersion:   "v1.0.0",
		ToVersion:     "v1.1.0",
		Target:        &target,
		Files: []PatchFile{{
			Path: "New.php", Status: "M", SHA256: CalculateSHA256([]byte("new")), Mode: 0644,
			SourceSHA256: CalculateSHA256([]byte("old")), SourceMode: 0644,
		}},
	}
	archive := filepath.Join(t.TempDir(), "component.tar.gz")
	writeApplyTestArchive(t, archive, manifest, []byte("new"))
	backupParent := persistentPatchTestDir(t, ".production-backup-")
	backup := filepath.Join(backupParent, "operation-code-backup")
	if _, err := CreateDurableBackupAt(manifest, install, backup); err != nil {
		t.Fatal(err)
	}
	if err := ApplyPatchInPlaceWithBackup(context.Background(), archive, install, backup, nil); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(filePath); err != nil || string(data) != "new" {
		t.Fatalf("target file %q %v", data, err)
	}
	if err := RecoverPatchInPlaceWithPolicy(install, backup, nil); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(filePath); err != nil || string(data) != "old" {
		t.Fatalf("source file %q %v", data, err)
	}
	if data, err := os.ReadFile(versionPath); err != nil || string(data) != "v1.0.0\n" {
		t.Fatalf("source version %q %v", data, err)
	}
	if info, err := os.Stat(versionPath); err != nil || info.Mode().Perm() != 0640 {
		t.Fatalf("version metadata changed: %v %v", info, err)
	}
}

func TestProductionRecoveryHandlesInterruptedApply(t *testing.T) {
	install := persistentPatchTestDir(t, ".production-install-")
	if err := os.WriteFile(filepath.Join(install, "version.txt"), []byte("v1.0.0\n"), 0644); err != nil {
		t.Fatal(err)
	}
	filePath := filepath.Join(install, "New.php")
	if err := os.WriteFile(filePath, []byte("old"), 0644); err != nil {
		t.Fatal(err)
	}
	manifest := PatchManifest{FormatVersion: 2, FromVersion: "v1.0.0", ToVersion: "v1.1.0", Files: []PatchFile{{
		Path: "New.php", Status: "M", SHA256: CalculateSHA256([]byte("new")), Mode: 0644,
		SourceSHA256: CalculateSHA256([]byte("old")), SourceMode: 0644,
	}}}
	backup := filepath.Join(persistentPatchTestDir(t, ".production-backup-"), "operation-code-backup")
	if _, err := CreateDurableBackupAt(manifest, install, backup); err != nil {
		t.Fatal(err)
	}
	// Simulate a crash after one target file was published but before the
	// version receipt changed.
	if err := os.WriteFile(filePath, []byte("new"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := RecoverPatchInPlaceWithPolicy(install, backup, nil); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(filePath); err != nil || string(data) != "old" {
		t.Fatalf("interrupted recovery %q %v", data, err)
	}
	// Recovery is idempotent while the failed operation remains fenced.
	if err := RecoverPatchInPlaceWithPolicy(install, backup, nil); err != nil {
		t.Fatal(err)
	}
}

// Production backups intentionally reject volatile /tmp paths. Build the
// fixture under the checked-out workspace so the test exercises the same
// persistent-path contract as a real installation.
func persistentPatchTestDir(t *testing.T, pattern string) string {
	t.Helper()
	dir, err := os.MkdirTemp(".", pattern)
	if err != nil {
		t.Fatal(err)
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		_ = os.RemoveAll(dir)
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(abs) })
	return abs
}
