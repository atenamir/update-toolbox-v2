// Package selfupdate authenticates and installs a standalone Linux Toolbox
// binary. The service must be stopped by the deployment supervisor first.
package selfupdate

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/atenamir/update-toolbox-v2/internal/version"
)

const domain = "update-toolbox-v2/self-update/v1:"
const MaxBinarySize = 256 << 20

type Release struct {
	From   string `json:"from"`
	To     string `json:"to"`
	OS     string `json:"os"`
	Arch   string `json:"arch"`
	SHA256 string `json:"sha256"`
}

// ReadRelease decodes the small, strict, signed self-update manifest. Keeping
// this parser in the authentication package prevents the offline command and
// integrated bundle path from accepting subtly different documents.
func ReadRelease(path string) (Release, error) {
	var r Release
	f, err := os.Open(path)
	if err != nil {
		return r, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, 4097))
	if err != nil {
		return r, err
	}
	if len(b) > 4096 {
		return r, errors.New("self-update manifest too large")
	}
	decoder := json.NewDecoder(bytes.NewReader(b))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&r); err != nil {
		return r, err
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return r, errors.New("invalid self-update manifest")
	}
	if _, err := message(r); err != nil {
		return Release{}, err
	}
	return r, nil
}

// ValidateRelease performs structural and transition validation without
// claiming authenticity. Verify must still be called with a trusted key.
func ValidateRelease(r Release) error {
	_, err := message(r)
	return err
}

func message(r Release) ([]byte, error) {
	digest, err := hex.DecodeString(r.SHA256)
	if err != nil || len(digest) != sha256.Size || hex.EncodeToString(digest) != r.SHA256 {
		return nil, errors.New("invalid binary digest")
	}
	if r.OS != "linux" || r.Arch == "" {
		return nil, errors.New("self-update release must target Linux")
	}
	if _, err := version.ValidateTransition(r.From, r.From, r.To, version.TransitionPolicy{}); err != nil {
		return nil, err
	}
	b, err := json.Marshal(r)
	return append([]byte(domain), b...), err
}

func Sign(r Release, seed []byte) ([]byte, error) {
	m, err := message(r)
	if err != nil {
		return nil, err
	}
	if len(seed) != ed25519.SeedSize {
		return nil, errors.New("invalid signing seed")
	}
	return ed25519.Sign(ed25519.NewKeyFromSeed(seed), m), nil
}

func Verify(r Release, installed, osName, arch, keyHex string, sig []byte) error {
	m, err := message(r)
	if err != nil {
		return err
	}
	key, err := hex.DecodeString(keyHex)
	if err != nil || len(key) != ed25519.PublicKeySize || !ed25519.Verify(ed25519.PublicKey(key), m, sig) {
		return errors.New("invalid self-update signature")
	}
	if r.OS != osName || r.Arch != arch {
		return errors.New("self-update target does not match host")
	}
	if _, err := version.ValidateTransition(installed, r.From, r.To, version.TransitionPolicy{}); err != nil {
		return fmt.Errorf("self-update transition: %w", err)
	}
	return nil
}
