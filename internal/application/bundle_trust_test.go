package application

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"os"
	"path/filepath"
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
