package patch

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestHostVerificationRejectsDriftAndChecksTarget(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux host fixture")
	}
	install := t.TempDir()
	archive := filepath.Join(t.TempDir(), "patch.tar.gz")
	m := PatchManifest{FormatVersion: 2, FromVersion: "v1.0.0", ToVersion: "v1.1.0", Files: []PatchFile{{Path: "New.php", Status: "M", SHA256: CalculateSHA256([]byte("new")), Mode: 0644, SourceSHA256: CalculateSHA256([]byte("old")), SourceMode: 0644}}}
	writeApplyTestArchive(t, archive, m, []byte("new"))
	ctx := context.Background()
	digest, err := HashBundleSnapshot(ctx, archive)
	if err != nil {
		t.Fatal(err)
	}
	name := filepath.Join(install, "New.php")
	write := func(v string) {
		t.Helper()
		if err := os.WriteFile(name, []byte(v), 0644); err != nil {
			t.Fatal(err)
		}
	}
	write("old")
	if err := VerifyInstallationTransition(ctx, archive, digest, install, nil, false); err != nil {
		t.Fatal(err)
	}
	write("drift")
	if err := VerifyInstallationTransition(ctx, archive, digest, install, nil, false); err == nil {
		t.Fatal("source drift accepted")
	}
	write("new")
	if err := VerifyInstallationTransition(ctx, archive, digest, install, nil, true); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(name, 0755); err != nil {
		t.Fatal(err)
	}
	if err := VerifyInstallationTransition(ctx, archive, digest, install, nil, true); err == nil {
		t.Fatal("mode drift accepted")
	}
	if err := os.Remove(name); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(install, "other.php")
	if err := os.WriteFile(other, []byte("new"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(other, name); err != nil {
		t.Fatal(err)
	}
	if err := VerifyInstallationTransition(ctx, archive, digest, install, nil, true); err == nil {
		t.Fatal("symlink accepted")
	}
}
