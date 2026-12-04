package patch

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"
)

func TestSealedBundleRejectsTamperedPayload(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	raw := []byte("compressed artifact bytes")
	digest := CalculateSHA256(raw)
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	sig, err := BundleSignature(digest, priv.Seed())
	if err != nil {
		t.Fatal(err)
	}
	sealed := filepath.Join(dir, "signed.utbx")
	data := append(append([]byte(sealedMagic), sig...), raw...)
	if err := os.WriteFile(sealed, data, 0600); err != nil {
		t.Fatal(err)
	}
	output := filepath.Join(dir, "raw.tar.gz")
	got, err := UnsealBundleSnapshotContext(ctx, sealed, output, hex.EncodeToString(pub))
	if err != nil || got != digest {
		t.Fatalf("unseal: %q %v", got, err)
	}
	if err := os.Remove(output); err != nil {
		t.Fatal(err)
	}
	data[len(data)-1] ^= 1
	if err := os.WriteFile(sealed, data, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := UnsealBundleSnapshotContext(ctx, sealed, output, hex.EncodeToString(pub)); err == nil {
		t.Fatal("tampered upload accepted")
	}
	if _, err := os.Stat(output); !os.IsNotExist(err) {
		t.Fatal("unverified payload retained")
	}
}
