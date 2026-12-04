package patch

import (
	"archive/tar"
	"compress/gzip"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestExecutableModesApplyAndRecover(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("POSIX permission test")
	}
	install := t.TempDir()
	write := func(name string, mode os.FileMode) {
		t.Helper()
		p := filepath.Join(install, name)
		if err := os.WriteFile(p, []byte("old"), mode); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(p, mode); err != nil {
			t.Fatal(err)
		}
	}
	write("version.txt", 0644)
	if err := os.WriteFile(filepath.Join(install, "version.txt"), []byte("1.0.0"), 0644); err != nil {
		t.Fatal(err)
	}
	write(".env", 0600)
	write("enable.sh", 0640)
	write("disable.sh", 0755)
	write("deleted.sh", 0750)
	hash := CalculateSHA256([]byte("new"))
	m := PatchManifest{FromVersion: "1.0.0", ToVersion: "1.1.0", Files: []PatchFile{
		{Path: "added.sh", Status: "A", SHA256: hash, Mode: 0755},
		{Path: "enable.sh", Status: "M", SHA256: hash, Mode: 0755},
		{Path: "disable.sh", Status: "M", SHA256: hash, Mode: 0644},
		{Path: "deleted.sh", Status: "D"},
	}}
	p := filepath.Join(t.TempDir(), "mode.tar.gz")
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	data, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	if err := writeTarEntry(tw, "manifest.json", data); err != nil {
		t.Fatal(err)
	}
	for _, entry := range m.Files {
		if entry.Status == "D" {
			continue
		}
		if err := writeTarEntryMode(tw, "files/"+entry.Path, []byte("new"), int64(entry.Mode)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	updated, backup, err := ApplyPatchToCopy(p, install)
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(filepath.Dir(updated))
	defer os.RemoveAll(backup)
	check := func(dir, name string, mode os.FileMode) {
		t.Helper()
		info, err := os.Stat(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != mode {
			t.Errorf("%s: got %o, want %o", name, info.Mode().Perm(), mode)
		}
	}
	check(updated, ".env", 0600)
	check(updated, "added.sh", 0755)
	check(updated, "enable.sh", 0755)
	check(updated, "disable.sh", 0644)
	recovered, err := RecoverPatchToCopy(updated, backup)
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(filepath.Dir(recovered))
	check(recovered, ".env", 0600)
	check(recovered, "enable.sh", 0640)
	check(recovered, "disable.sh", 0755)
	check(recovered, "deleted.sh", 0750)
}

func TestRejectUnsafeTargetMode(t *testing.T) {
	m := PatchManifest{FromVersion: "1.0.0", ToVersion: "1.1.0", Files: []PatchFile{
		{Path: "unsafe.sh", Status: "A", SHA256: CalculateSHA256([]byte("fixture")), Mode: 04755},
	}}
	if ValidatePatchManifest(m) == nil {
		t.Fatal("setuid mode accepted")
	}
}
