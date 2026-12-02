package patch

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"testing"
)

func TestBundleSignatureBindsArtifactAndSigner(t *testing.T) {
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	digest := CalculateSHA256([]byte("original bundle"))
	signature, err := BundleSignature(digest, private.Seed())
	if err != nil {
		t.Fatal(err)
	}
	key := hex.EncodeToString(public)
	if err := VerifyBundleSignature(digest, key, signature); err != nil {
		t.Fatal(err)
	}
	other, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if VerifyBundleSignature(digest, hex.EncodeToString(other), signature) == nil {
		t.Fatal("wrong signer accepted")
	}
	if VerifyBundleSignature(CalculateSHA256([]byte("altered bundle")), key, signature) == nil {
		t.Fatal("modified artifact accepted")
	}
	if VerifyBundleSignature(digest, key, nil) == nil {
		t.Fatal("missing signature accepted")
	}
	signature[0] ^= 1
	if VerifyBundleSignature(digest, key, signature) == nil {
		t.Fatal("modified signature accepted")
	}
}
