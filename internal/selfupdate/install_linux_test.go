//go:build linux

package selfupdate

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestInstallAndExactRollback(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "toolbox")
	candidate := filepath.Join(dir, "candidate")
	old := []byte("#!/bin/sh\necho 'Version: 1.0.0'\n")
	newBytes := []byte("#!/bin/sh\necho 'Version: 1.1.0'\n")
	for p, b := range map[string][]byte{target: old, candidate: newBytes} {
		if err := os.WriteFile(p, b, 0700); err != nil {
			t.Fatal(err)
		}
	}
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	r := Release{From: "1.0.0", To: "1.1.0", OS: "linux", Arch: runtime.GOARCH, SHA256: fmt.Sprintf("%x", sha256.Sum256(newBytes))}
	sig, err := Sign(r, priv.Seed())
	if err != nil {
		t.Fatal(err)
	}
	key := hex.EncodeToString(pub)
	ctx := context.Background()
	if err := os.WriteFile(candidate, []byte("tampered"), 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := Install(ctx, target, candidate, r.From, key, r, sig); err == nil {
		t.Fatal("tampered candidate accepted")
	}
	if err := os.WriteFile(candidate, newBytes, 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := Install(ctx, target, candidate, r.From, key, r, sig); err != nil {
		t.Fatal(err)
	}
	check := func(path string, want []byte) {
		t.Helper()
		got, err := os.ReadFile(path)
		if err != nil || string(got) != string(want) {
			t.Fatalf("unexpected %s: %q %v", path, got, err)
		}
	}
	check(target, newBytes)
	check(previousPath(target), old)
	if err := Rollback(ctx, target); err != nil {
		t.Fatal(err)
	}
	if err := Rollback(ctx, target); err != nil {
		t.Fatal(err)
	}
	check(target, old)
	check(previousPath(target), old)
	if err := Finalize(ctx, target); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(receiptPath(target)); !os.IsNotExist(err) {
		t.Fatal("receipt not finalized")
	}
}

func TestReceiptBeforePredecessorCrashRecovery(t *testing.T) {
	target := filepath.Join(t.TempDir(), "toolbox")
	old := []byte("#!/bin/sh\necho 'Version: 1.0.0'\n")
	if err := os.WriteFile(target, old, 0700); err != nil {
		t.Fatal(err)
	}
	r := Receipt{From: "1.0.0", To: "1.1.0", PreviousSHA256: fmt.Sprintf("%x", sha256.Sum256(old)), NewSHA256: fmt.Sprintf("%x", sha256.Sum256([]byte("next")))}
	if err := publishReceipt(target, r); err != nil {
		t.Fatal(err)
	}
	if err := Rollback(context.Background(), target); err != nil {
		t.Fatal(err)
	}
	if err := Finalize(context.Background(), target); err != nil {
		t.Fatal(err)
	}
	if err := CheckPending(target); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(target)
	if err != nil || string(got) != string(old) {
		t.Fatal("old executable changed", err)
	}
}

func TestLegacyUnpublishedPredecessorRecovery(t *testing.T) {
	target := filepath.Join(t.TempDir(), "toolbox")
	if err := os.WriteFile(target, []byte("unchanged"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(previousPath(target), []byte("different inode"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := Rollback(context.Background(), target); err == nil {
		t.Fatal("unrelated predecessor accepted")
	}
	if err := os.Remove(previousPath(target)); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(target, previousPath(target)); err != nil {
		t.Fatal(err)
	}
	if err := Rollback(context.Background(), target); err != nil {
		t.Fatal(err)
	}
	if err := Finalize(context.Background(), target); err != nil {
		t.Fatal(err)
	}
	if err := CheckPending(target); err != nil {
		t.Fatal(err)
	}
}

func TestInstallWithVersionRollbackIsIdempotent(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "toolbox")
	candidate := filepath.Join(dir, "candidate")
	versionFile := filepath.Join(dir, "version.txt")
	old := []byte("#!/bin/sh\necho 'Version: 1.0.0'\n")
	next := []byte("#!/bin/sh\necho 'Version: 1.1.0'\n")
	for path, value := range map[string][]byte{target: old, candidate: next} {
		if err := os.WriteFile(path, value, 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(versionFile, []byte("1.0.0\n"), 0644); err != nil {
		t.Fatal(err)
	}
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	release := Release{From: "1.0.0", To: "1.1.0", OS: "linux", Arch: runtime.GOARCH, SHA256: fmt.Sprintf("%x", sha256.Sum256(next))}
	signature, err := Sign(release, priv.Seed())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := InstallWithVersion(context.Background(), target, candidate, versionFile, release.From, hex.EncodeToString(pub), release, signature); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(versionFile); string(got) != "1.1.0\n" {
		t.Fatalf("target version not published: %q", got)
	}
	if err := Rollback(context.Background(), target); err != nil {
		t.Fatal(err)
	}
	if err := Rollback(context.Background(), target); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(versionFile); string(got) != "1.0.0\n" {
		t.Fatalf("source version not restored: %q", got)
	}
	if got, _ := os.ReadFile(target); string(got) != string(old) {
		t.Fatal("source binary not restored")
	}
	if err := Finalize(context.Background(), target); err != nil {
		t.Fatal(err)
	}
}
