package patch

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestBackupCreatedUnderExplicitRoot(t *testing.T) {
	root := t.TempDir()
	if runtime.GOOS == "linux" {
		root = "/tmp"
	}
	installation := t.TempDir()
	manifest := PatchManifest{FromVersion: "v1.0.0", ToVersion: "v1.1.0", Files: []PatchFile{}}
	backup, err := CreateBackupAt(manifest, installation, root)
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(backup)
	relative, err := filepath.Rel(root, backup)
	if err != nil {
		t.Fatal(err)
	}
	if relative == ".." || strings.HasPrefix(relative, ".."+string(os.PathSeparator)) || filepath.IsAbs(relative) {
		t.Fatalf("backup escapes selected root: %q", backup)
	}
	info, err := os.Stat(backup)
	if err != nil {
		t.Fatal(err)
	}
	if !info.IsDir() {
		t.Fatalf("backup path is not a directory: %s (%v)", backup, info.Mode())
	}
	// Windows exposes ACLs rather than POSIX permission bits; Go's Mode().Perm()
	// can show 0777 there even when os.MkdirTemp created the directory correctly.
	// Enforce POSIX owner-only permissions on the actual Linux deployment target.
	if runtime.GOOS == "linux" && info.Mode().Perm()&0077 != 0 {
		t.Fatalf("Linux backup directory is not owner-only: %s (%v)", backup, info.Mode())
	}
}

func TestLinuxBackupRootCannotEscapeTmp(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux filesystem policy")
	}
	manifest := PatchManifest{FromVersion: "v1.0.0", ToVersion: "v1.1.0"}
	if _, err := CreateBackupAt(manifest, t.TempDir(), t.TempDir()); err == nil {
		t.Fatal("expected Linux /tmp policy rejection")
	}
}

func TestBackupRootMustBeAbsolute(t *testing.T) {
	manifest := PatchManifest{FromVersion: "v1.0.0", ToVersion: "v1.1.0"}
	if _, err := CreateBackupAt(manifest, t.TempDir(), "relative"); err == nil {
		t.Fatal("expected rejection of relative backup root")
	}
}
