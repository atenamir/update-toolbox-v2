package patch

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"

	"github.com/atenamir/update-toolbox-v2/internal/runtimeconfig"
)

// The transport envelope adds a fixed magic prefix and the existing
// Ed25519 signature to the unchanged compressed V2 bundle. No new archive
// format is parsed before the signature is verified.
const sealedMagic = "UTBX-SIGNED-V2\n"
const sealedHeaderSize = len(sealedMagic) + SignatureSize
const sealedLimit int64 = 64 << 30

// IsSealedBundleSnapshot only inspects an already isolated regular file.
func IsSealedBundleSnapshot(path string) (bool, error) {
	f, err := os.Open(path)
	if err != nil {
		return false, err
	}
	defer f.Close()
	magic := make([]byte, len(sealedMagic))
	_, err = io.ReadFull(f, magic)
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return bytes.Equal(magic, []byte(sealedMagic)), nil
}

// SealBundleContext authenticates a verified private bundle snapshot and
// publishes one immutable upload file without overwriting an existing file.
func SealBundleContext(ctx context.Context, bundle, output string, seed []byte) error {
	if ctx == nil || output == "" {
		return errors.New("context and output required")
	}
	snapshot, cleanup, err := CaptureBundleSnapshotInContext(ctx, "", bundle)
	if err != nil {
		return err
	}
	defer cleanup()
	_, digest, err := ReadPrivateBundleSnapshotIdentityContext(ctx, snapshot)
	if err != nil {
		return err
	}
	signature, err := BundleSignature(digest, seed)
	if err != nil {
		return err
	}
	in, err := os.Open(snapshot)
	if err != nil {
		return err
	}
	defer in.Close()
	info, err := in.Stat()
	if err != nil {
		return err
	}
	if info.Size() < 1 || info.Size() > sealedLimit-int64(sealedHeaderSize) {
		return errors.New("sealed bundle exceeds size limit")
	}
	if err := runtimeconfig.CheckCopySpace(filepath.Dir(output), uint64(info.Size()+int64(sealedHeaderSize))); err != nil {
		return err
	}
	out, err := os.CreateTemp(filepath.Dir(output), ".toolbox-sealed-*")
	if err != nil {
		return err
	}
	defer os.Remove(out.Name())
	defer out.Close()
	if _, err := io.WriteString(out, sealedMagic); err != nil {
		return err
	}
	if _, err := out.Write(signature); err != nil {
		return err
	}
	h := sha256.New()
	reader := contextBundleReader{ctx: ctx, reader: in}
	if _, err := io.CopyN(io.MultiWriter(out, h), reader, info.Size()); err != nil {
		return err
	}
	var extra [1]byte
	if n, err := reader.Read(extra[:]); n != 0 || err != io.EOF || hex.EncodeToString(h.Sum(nil)) != digest {
		return errors.New("bundle snapshot changed before sealing")
	}
	if err := out.Sync(); err != nil {
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return os.Link(out.Name(), output)
}

// UnsealBundleSnapshotContext extracts only fixed framing into private files.
// The compressed payload is hashed and authenticated before any archive
// parser may consume it. Caller owns the private directory and cleanup.
func UnsealBundleSnapshotContext(ctx context.Context, sealed, output, publicKey string) (string, error) {
	if ctx == nil || publicKey == "" {
		return "", errors.New("context and trusted signing key required")
	}
	f, err := os.Open(sealed)
	if err != nil {
		return "", err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() || info.Size() <= int64(sealedHeaderSize) || info.Size() > sealedLimit {
		return "", errors.New("invalid sealed bundle size")
	}
	header := make([]byte, sealedHeaderSize)
	if _, err := io.ReadFull(f, header); err != nil {
		return "", err
	}
	if !bytes.Equal(header[:len(sealedMagic)], []byte(sealedMagic)) {
		return "", errors.New("invalid sealed bundle magic")
	}
	size := info.Size() - int64(sealedHeaderSize)
	if err := runtimeconfig.CheckCopySpace(filepath.Dir(output), uint64(size)); err != nil {
		return "", err
	}
	out, err := os.OpenFile(output, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return "", err
	}
	success := false
	defer func() {
		_ = out.Close()
		if !success {
			_ = os.Remove(output)
		}
	}()
	h := sha256.New()
	reader := contextBundleReader{ctx: ctx, reader: f}
	if _, err := io.CopyN(io.MultiWriter(out, h), reader, size); err != nil {
		return "", err
	}
	var extra [1]byte
	if n, err := reader.Read(extra[:]); n != 0 || err != io.EOF {
		return "", errors.New("sealed bundle changed or cancelled")
	}
	digest := hex.EncodeToString(h.Sum(nil))
	if err := VerifyBundleSignature(digest, publicKey, header[len(sealedMagic):]); err != nil {
		return "", err
	}
	if err := out.Sync(); err != nil {
		return "", err
	}
	if err := out.Close(); err != nil {
		return "", err
	}
	success = true
	return digest, nil
}
