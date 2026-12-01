package version

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFileSourceDetect(t *testing.T) {
	path := filepath.Join(t.TempDir(), "version.txt")
	if err := os.WriteFile(path, []byte("v1.10.0\n"), 0600); err != nil {
		t.Fatal(err)
	}
	value, err := (FileSource{Path: path}).Detect(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if value.String() != "v1.10.0" || value.Scheme() != SchemeSemVer {
		t.Fatalf("unexpected version: %#v", value)
	}
}

func TestFileSourceRejectsOversizeFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "version.txt")
	if err := os.WriteFile(path, []byte("12345"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := (FileSource{Path: path, MaxBytes: 4}).Detect(context.Background()); err == nil {
		t.Fatal("expected oversized version file error")
	}
}

func TestDetectInstalledComponents(t *testing.T) {
	dir := t.TempDir()
	write := func(name, value string) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	installed, err := DetectInstalled(context.Background(),
		FileSource{Path: write("platform", "1.0.0")},
		map[string]Source{
			"baadbaan": FileSource{Path: write("baadbaan", "release-17"), Scheme: SchemeOpaque},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	if installed.Platform.String() != "1.0.0" || installed.Components["baadbaan"].String() != "release-17" {
		t.Fatalf("unexpected installed versions: %#v", installed)
	}
}

func TestFileSourceHonorsCanceledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := (FileSource{Path: "unused"}).Detect(ctx); err != context.Canceled {
		t.Fatalf("error = %v, want context.Canceled", err)
	}
}

func TestFileSourceRejectsSymlink(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "actual.txt")
	link := filepath.Join(dir, "link.txt")
	if err := os.WriteFile(target, []byte("1.0.0"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlink creation unavailable: %v", err)
	}
	_, err := (FileSource{Path: link}).Detect(context.Background())
	if err == nil || !strings.Contains(err.Error(), "symlink") {
		t.Fatalf("error = %v, want symlink rejection", err)
	}
}

func TestDetectInstalledRejectsNilContext(t *testing.T) {
	if _, err := DetectInstalled(nil, nil, nil); err == nil {
		t.Fatal("expected nil-context error")
	}
	if _, err := (FileSource{Path: "unused"}).Detect(nil); err == nil {
		t.Fatal("expected nil-context error")
	}
}

func TestFileSourceRejectsJSONInsteadOfPlainVersion(t *testing.T) {
	path := filepath.Join(t.TempDir(), "version.json")
	if err := os.WriteFile(path, []byte(`{"version":"20.1.23"}`), 0600); err != nil {
		t.Fatal(err)
	}
	// JSON must never masquerade as a valid opaque version in auto mode.
	if _, err := (FileSource{Path: path}).Detect(context.Background()); err == nil {
		t.Fatal("expected parse error for non-plain-text version source")
	}
}
