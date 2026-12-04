package patch

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSignedVendorArtifactRoundTrip(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "old.lock")
	archiveTestWriteFile(t, source, `{"packages":[{"name":"fixture/pkg","version":"1.0.0"}]}`)
	target := filepath.Join(root, "target")
	archiveTestWriteFile(t, filepath.Join(target, "composer.json"), `{"require":{"fixture/pkg":"1.1.0"}}`)
	lock := `{"packages":[{"name":"fixture/pkg","version":"1.1.0"}]}`
	archiveTestWriteFile(t, filepath.Join(target, "composer.lock"), lock)
	archiveTestWriteFile(t, filepath.Join(target, "vendor", "composer", "installed.json"), lock)
	archiveTestWriteFile(t, filepath.Join(target, "vendor", "fixture", "pkg", "code.php"), "<?php return 42;")
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(root, "artifact")
	if err := BuildVendorArtifact(context.Background(), source, target, dest, private.Seed()); err != nil {
		t.Fatal(err)
	}
	extracted, err := ExtractVendorArtifact(context.Background(), dest, source, hex.EncodeToString(public))
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(extracted)
	got, err := os.ReadFile(filepath.Join(extracted, "vendor", "fixture", "pkg", "code.php"))
	if err != nil || string(got) != "<?php return 42;" {
		t.Fatalf("vendor mismatch %q %v", got, err)
	}
	wrong := filepath.Join(root, "wrong.lock")
	archiveTestWriteFile(t, wrong, "wrong")
	if dir, err := ExtractVendorArtifact(context.Background(), dest, wrong, hex.EncodeToString(public)); err == nil {
		_ = os.RemoveAll(dir)
		t.Fatal("wrong source lock accepted")
	}
	if err := os.WriteFile(filepath.Join(dest, "vendor.sig"), make([]byte, 64), 0600); err != nil {
		t.Fatal(err)
	}
	if dir, err := ExtractVendorArtifact(context.Background(), dest, source, hex.EncodeToString(public)); err == nil || !strings.Contains(err.Error(), "signature") {
		_ = os.RemoveAll(dir)
		t.Fatalf("invalid signature accepted: %v", err)
	}
}

func TestVendorArtifactRejectsIncompleteInstalledInventory(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "source.lock")
	archiveTestWriteFile(t, source, "old")
	target := filepath.Join(root, "target")
	archiveTestWriteFile(t, filepath.Join(target, "composer.json"), "{}")
	archiveTestWriteFile(t, filepath.Join(target, "composer.lock"), `{"packages":[{"name":"fixture/pkg","version":"1.1.0"}]}`)
	archiveTestWriteFile(t, filepath.Join(target, "vendor", "composer", "installed.json"), `{"packages":[]}`)
	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(root, "artifact")
	if err := BuildVendorArtifact(context.Background(), source, target, dest, private.Seed()); err == nil {
		t.Fatal("incomplete vendor accepted")
	}
	if _, err := os.Lstat(dest); !os.IsNotExist(err) {
		t.Fatalf("incomplete artifact published: %v", err)
	}
}
