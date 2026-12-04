package patch

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"runtime"
)

const signatureDomain = "update-toolbox-v2/bundle-sha256/v1:"
const SignatureSize = ed25519.SignatureSize

// BundleSignature signs a domain-separated digest of the complete compressed
// artifact, including release history, target and every component archive.
func BundleSignature(digest string, seed []byte) ([]byte, error) {
	message, err := signatureMessage(digest)
	if err != nil {
		return nil, err
	}
	if len(seed) != ed25519.SeedSize {
		return nil, errors.New("Ed25519 seed must contain exactly 32 bytes")
	}
	return ed25519.Sign(ed25519.NewKeyFromSeed(seed), message), nil
}

func signatureMessage(digest string) ([]byte, error) {
	data, err := hex.DecodeString(digest)
	if err != nil || len(data) != sha256.Size || hex.EncodeToString(data) != digest {
		return nil, errors.New("invalid canonical bundle SHA256")
	}
	return append([]byte(signatureDomain), data...), nil
}

func VerifyBundleSignature(digest, publicKeyHex string, signature []byte) error {
	message, err := signatureMessage(digest)
	if err != nil {
		return err
	}
	key, err := hex.DecodeString(publicKeyHex)
	if err != nil || len(key) != ed25519.PublicKeySize {
		return errors.New("invalid trusted Ed25519 public key")
	}
	if len(signature) != SignatureSize || !ed25519.Verify(ed25519.PublicKey(key), message, signature) {
		return errors.New("bundle signature verification failed")
	}
	return nil
}

// ReadSignature reads a bounded detached signature from an operator-approved
// path. Its contents are untrusted until cryptographic verification.
func ReadSignature(path string) ([]byte, error) {
	return readExactRegularFile(path, SignatureSize, false)
}

func ReadSigningSeed(path string) ([]byte, error) {
	return readExactRegularFile(path, ed25519.SeedSize, true)
}

func readExactRegularFile(path string, size int, private bool) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() != int64(size) {
		return nil, fmt.Errorf("expected regular file containing exactly %d bytes", size)
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !os.SameFile(info, opened) || !opened.Mode().IsRegular() {
		return nil, errors.New("input file changed during open")
	}
	if private && runtime.GOOS != "windows" && opened.Mode().Perm()&0077 != 0 {
		return nil, errors.New("signing seed must not be accessible to group or other users")
	}
	data, err := io.ReadAll(io.LimitReader(f, int64(size)+1))
	if err != nil {
		return nil, err
	}
	if len(data) != size {
		return nil, errors.New("input size changed")
	}
	return data, nil
}
