package selfupdate

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"strings"
	"testing"
)

func TestSignedReleaseBindsVersionTargetAndBinary(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	r := Release{From: "1.0.0", To: "1.1.0", OS: "linux", Arch: "amd64", SHA256: strings.Repeat("a", 64)}
	sig, err := Sign(r, priv.Seed())
	if err != nil {
		t.Fatal(err)
	}
	key := hex.EncodeToString(pub)
	if err := Verify(r, r.From, r.OS, r.Arch, key, sig); err != nil {
		t.Fatal(err)
	}
	for _, altered := range []Release{
		{From: r.From, To: "1.2.0", OS: r.OS, Arch: r.Arch, SHA256: r.SHA256},
		{From: r.From, To: r.To, OS: r.OS, Arch: "arm64", SHA256: r.SHA256},
		{From: r.From, To: r.To, OS: r.OS, Arch: r.Arch, SHA256: strings.Repeat("b", 64)},
	} {
		if err := Verify(altered, r.From, r.OS, r.Arch, key, sig); err == nil {
			t.Fatal("modified release accepted")
		}
	}
	if err := Verify(r, "1.0.1", r.OS, r.Arch, key, sig); err == nil {
		t.Fatal("wrong installed source accepted")
	}
	r.To = "0.9.0"
	if _, err := Sign(r, priv.Seed()); err == nil {
		t.Fatal("downgrade signed")
	}
}
