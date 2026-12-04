package application

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/atenamir/update-toolbox-v2/internal/patch"
	"github.com/atenamir/update-toolbox-v2/internal/runtimeconfig"
)

func TestConfiguredBundleTrustFailsClosed(t *testing.T) {
	cfg := runtimeconfig.Default()
	cfg.RequireBundleSignature = true
	path := filepath.Join(t.TempDir(), "release.tar.gz")
	digest := patch.CalculateSHA256([]byte("fixture"))
	if cfg.Validate() == nil || VerifyConfiguredBundleTrust(cfg, path, digest) == nil {
		t.Fatal("required signature without trusted key accepted")
	}
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	cfg.BundlePublicKey = hex.EncodeToString(public)
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	if VerifyConfiguredBundleTrust(cfg, path, digest) == nil {
		t.Fatal("missing signature accepted")
	}
	signature, err := patch.BundleSignature(digest, private.Seed())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path+".sig", signature, 0600); err != nil {
		t.Fatal(err)
	}
	if err := VerifyConfiguredBundleTrust(cfg, path, digest); err != nil {
		t.Fatal(err)
	}
	if VerifyConfiguredBundleTrust(cfg, path, patch.CalculateSHA256([]byte("different bundle"))) == nil {
		t.Fatal("signature reused for different artifact")
	}
}

func TestConfiguredPreflightRejectsUntrustedBytesBeforeParsing(t *testing.T) {
	cfg := runtimeconfig.Default()
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	cfg.BundlePublicKey = hex.EncodeToString(public)
	cfg.RequireBundleSignature = true
	path := filepath.Join(t.TempDir(), "invalid.tar.gz")
	data := []byte("deliberately not gzip")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	req := PreflightRequest{BundlePath: path}
	if err := os.WriteFile(path+".sig", make([]byte, ed25519.SignatureSize), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := (Service{}).PreflightWithConfig(context.Background(), cfg, req); err == nil || !strings.Contains(err.Error(), "signature verification failed") {
		t.Fatalf("untrusted archive reached parser: %v", err)
	}
	signature, err := patch.BundleSignature(patch.CalculateSHA256(data), private.Seed())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path+".sig", signature, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := (Service{}).PreflightWithConfig(context.Background(), cfg, req); err == nil || !strings.Contains(err.Error(), "gzip") {
		t.Fatalf("signed malformed data should reach structural rejection: %v", err)
	}
}
