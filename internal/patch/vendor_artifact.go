package patch

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

const maxVendorMetadata int64 = 16 << 20

type VendorFile struct {
	Path   string `json:"path"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
	Mode   uint32 `json:"mode"`
}

type VendorArtifactManifest struct {
	FormatVersion    int          `json:"format_version"`
	SourceLockSHA256 string       `json:"source_lock_sha256"`
	Files            []VendorFile `json:"files"`
}

type composerPackage struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

type composerInventory struct {
	Packages []composerPackage `json:"packages"`
}

// validateVendorInventory requires the complete production package inventory
// from Composer 2. A lockfile alone is not evidence that vendor was installed.
func validateVendorInventory(root *os.Root) error {
	lock, err := readBackupRegularFile(root, "composer.lock", maxVendorMetadata)
	if err != nil {
		return err
	}
	installed, err := readBackupRegularFile(root, filepath.Join("vendor", "composer", "installed.json"), maxVendorMetadata)
	if err != nil {
		return err
	}
	var want, got composerInventory
	if err := json.Unmarshal(lock, &want); err != nil {
		return err
	}
	if err := json.Unmarshal(installed, &got); err != nil {
		return err
	}
	if want.Packages == nil || got.Packages == nil {
		return errors.New("Composer 2 package inventory required")
	}
	packages := map[string]string{}
	for _, p := range want.Packages {
		if p.Name == "" || p.Version == "" || packages[p.Name] != "" {
			return errors.New("invalid or duplicate locked package")
		}
		packages[p.Name] = p.Version
	}
	if len(got.Packages) != len(packages) {
		return errors.New("vendor inventory differs from production lock")
	}
	for _, p := range got.Packages {
		if p.Name == "" || p.Version == "" || packages[p.Name] != p.Version {
			return fmt.Errorf("vendor package differs from lock: %q", p.Name)
		}
		delete(packages, p.Name)
	}
	if len(packages) != 0 {
		return errors.New("locked packages missing from vendor")
	}
	if _, err := readBackupRegularFile(root, "composer.json", maxVendorMetadata); err != nil {
		return err
	}
	return nil
}

func vendorPathAllowed(name string) bool {
	return validPatchPath(name) && !protectedPatchPath(name) &&
		(name == "composer.json" || name == "composer.lock" || strings.HasPrefix(name, "vendor/"))
}

func canonicalDigest(s string) bool {
	b, err := hex.DecodeString(s)
	return err == nil && len(b) == sha256.Size && hex.EncodeToString(b) == s
}

func validateVendorManifest(m VendorArtifactManifest) error {
	if m.FormatVersion != 1 || !canonicalDigest(m.SourceLockSHA256) || len(m.Files) < 3 || len(m.Files) > maxArchiveFiles-1 {
		return errors.New("invalid vendor artifact manifest")
	}
	seen := map[string]bool{}
	var total int64
	for _, file := range m.Files {
		if !vendorPathAllowed(file.Path) || seen[strings.ToLower(file.Path)] ||
			file.Size < 0 || file.Size > maxComponentFileSize || file.Size > maxArchiveSize-total ||
			!canonicalDigest(file.SHA256) || (file.Mode != 0644 && file.Mode != 0755) {
			return fmt.Errorf("invalid vendor artifact entry: %q", file.Path)
		}
		seen[strings.ToLower(file.Path)] = true
		total += file.Size
	}
	for name := range seen {
		for i := strings.LastIndex(name, "/"); i >= 0; i = strings.LastIndex(name, "/") {
			name = name[:i]
			if seen[name] {
				return errors.New("vendor artifact file/directory collision")
			}
		}
	}
	for _, name := range []string{"composer.json", "composer.lock", "vendor/composer/installed.json"} {
		if !seen[name] {
			return fmt.Errorf("missing vendor artifact metadata %q", name)
		}
	}
	return nil
}

// BuildVendorArtifact packages a prepared, quiescent Composer --no-dev tree.
// It does not execute Composer scripts, read credentials, or mutate the live
// application. Build inputs are under the release operator's control.
func BuildVendorArtifact(ctx context.Context, sourceLock, preparedRoot, destination string, seed []byte) error {
	if ctx == nil || len(seed) != ed25519.SeedSize {
		return errors.New("context and signing seed required")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if !filepath.IsAbs(preparedRoot) || !filepath.IsAbs(destination) {
		return errors.New("absolute vendor build paths required")
	}
	source, err := readSourceLockDigest(sourceLock)
	if err != nil {
		return err
	}
	if _, err := os.Lstat(destination); !errors.Is(err, os.ErrNotExist) {
		return errors.New("vendor output must not exist")
	}
	root, err := os.OpenRoot(preparedRoot)
	if err != nil {
		return err
	}
	defer root.Close()
	if err := validateVendorInventory(root); err != nil {
		return err
	}
	m := VendorArtifactManifest{FormatVersion: 1, SourceLockSHA256: source}
	var total int64
	add := func(name string) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if !vendorPathAllowed(name) || len(m.Files) >= maxArchiveFiles-1 {
			return fmt.Errorf("unsafe or excessive vendor path %q", name)
		}
		rel := filepath.FromSlash(name)
		info, err := root.Lstat(rel)
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() || info.Size() < 0 || info.Size() > maxComponentFileSize || info.Size() > maxArchiveSize-total ||
			info.Mode()&(os.ModeSetuid|os.ModeSetgid|os.ModeSticky) != 0 {
			return fmt.Errorf("invalid vendor file %q", name)
		}
		hash, size, err := backupFileDigest(root, rel)
		if err != nil {
			return err
		}
		if size != info.Size() {
			return errors.New("vendor file size changed")
		}
		mode := uint32(0644)
		if info.Mode().Perm()&0100 != 0 {
			mode = 0755
		}
		m.Files = append(m.Files, VendorFile{Path: name, Size: size, SHA256: hash, Mode: mode})
		total += size
		return nil
	}
	for _, name := range []string{"composer.json", "composer.lock"} {
		if err := add(name); err != nil {
			return err
		}
	}
	// Walk the rooted tree; every non-directory entry must be regular.
	if err := filepath.WalkDir(filepath.Join(preparedRoot, "vendor"), func(p string, e os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if e.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(preparedRoot, p)
		if err != nil {
			return err
		}
		return add(filepath.ToSlash(rel))
	}); err != nil {
		return err
	}
	if err := validateVendorManifest(m); err != nil {
		return err
	}
	metadata, err := json.Marshal(m)
	if err != nil {
		return err
	}
	if int64(len(metadata)) > maxVendorMetadata {
		return errors.New("vendor manifest exceeds limit")
	}
	stage, err := os.MkdirTemp(filepath.Dir(destination), ".vendor-artifact-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	path := filepath.Join(stage, "vendor.tar.gz")
	output, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	writeErr := writeVendorArchive(ctx, output, root, m, metadata)
	if writeErr == nil {
		writeErr = output.Sync()
	}
	if err := errors.Join(writeErr, output.Close()); err != nil {
		return err
	}
	digest, err := HashBundleSnapshot(ctx, path)
	if err != nil {
		return err
	}
	signature, err := signVendorDigest(digest, seed)
	if err != nil {
		return err
	}
	sig, err := os.OpenFile(filepath.Join(stage, "vendor.sig"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, err = sig.Write(signature)
	if err == nil {
		err = sig.Sync()
	}
	if err := errors.Join(err, sig.Close()); err != nil {
		return err
	}
	// Reuse the reader before publication: the actual complete archive is
	// checked against Composer's locked production inventory again.
	public := ed25519.NewKeyFromSeed(seed).Public().(ed25519.PublicKey)
	extracted, err := ExtractVendorArtifact(ctx, stage, sourceLock, hex.EncodeToString(public))
	if err != nil {
		return err
	}
	if err := os.RemoveAll(extracted); err != nil {
		return err
	}
	if _, err := os.Lstat(destination); !errors.Is(err, os.ErrNotExist) {
		return errors.New("vendor artifact output already exists")
	}
	return os.Rename(stage, destination)
}

func readSourceLockDigest(path string) (string, error) {
	if !filepath.IsAbs(path) {
		return "", errors.New("absolute source composer.lock required")
	}
	root, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return "", err
	}
	defer root.Close()
	data, err := readBackupRegularFile(root, filepath.Base(path), maxVendorMetadata)
	if err != nil {
		return "", err
	}
	return CalculateSHA256(data), nil
}

func writeVendorArchive(ctx context.Context, output io.Writer, root *os.Root, m VendorArtifactManifest, metadata []byte) error {
	gz := gzip.NewWriter(output)
	tw := tar.NewWriter(gz)
	defer gz.Close()
	defer tw.Close()
	if err := writeTarEntry(tw, "vendor-manifest.json", metadata); err != nil {
		return err
	}
	for _, entry := range m.Files {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := tw.WriteHeader(&tar.Header{Name: entry.Path, Size: entry.Size, Mode: int64(entry.Mode), Typeflag: tar.TypeReg}); err != nil {
			return err
		}
		name := filepath.FromSlash(entry.Path)
		info, err := root.Lstat(name)
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() || info.Size() != entry.Size {
			return errors.New("vendor file changed")
		}
		file, err := root.Open(name)
		if err != nil {
			return err
		}
		opened, err := file.Stat()
		if err != nil || !os.SameFile(info, opened) || opened.Size() != entry.Size {
			_ = file.Close()
			return errors.New("vendor file changed during open")
		}
		h := sha256.New()
		reader := contextBundleReader{ctx: ctx, reader: file}
		_, err = io.CopyN(io.MultiWriter(tw, h), reader, entry.Size)
		if err == nil {
			var extra [1]byte
			if n, e := reader.Read(extra[:]); n != 0 || e != io.EOF || hex.EncodeToString(h.Sum(nil)) != entry.SHA256 {
				err = errors.New("vendor file changed during archive")
			}
		}
		if err := errors.Join(err, file.Close()); err != nil {
			return err
		}
	}
	if err := tw.Close(); err != nil {
		return err
	}
	return gz.Close()
}

func vendorSignatureMessage(digest string) ([]byte, error) {
	if !canonicalDigest(digest) {
		return nil, errors.New("invalid vendor digest")
	}
	b, _ := hex.DecodeString(digest)
	return append([]byte("update-toolbox-v2/vendor-sha256/v1:"), b...), nil
}

func signVendorDigest(digest string, seed []byte) ([]byte, error) {
	message, err := vendorSignatureMessage(digest)
	if err != nil {
		return nil, err
	}
	return ed25519.Sign(ed25519.NewKeyFromSeed(seed), message), nil
}

// ExtractVendorArtifact authenticates the compressed snapshot before parsing.
// It returns a private, fully verified target composer.json/lock/vendor tree.
// It intentionally never replaces a live installation or bypasses the update
// engine's Composer fail-closed guard.
func ExtractVendorArtifact(ctx context.Context, artifactDir, sourceLock, publicKey string) (string, error) {
	if ctx == nil {
		return "", errors.New("context required")
	}
	source, err := readSourceLockDigest(sourceLock)
	if err != nil {
		return "", err
	}
	snapshot, cleanup, err := CaptureBundleSnapshotInContext(ctx, "", filepath.Join(artifactDir, "vendor.tar.gz"))
	if err != nil {
		return "", err
	}
	defer cleanup()
	digest, err := HashBundleSnapshot(ctx, snapshot)
	if err != nil {
		return "", err
	}
	message, err := vendorSignatureMessage(digest)
	if err != nil {
		return "", err
	}
	key, err := hex.DecodeString(publicKey)
	if err != nil || len(key) != ed25519.PublicKeySize {
		return "", errors.New("invalid trusted vendor public key")
	}
	sig, err := ReadSignature(filepath.Join(artifactDir, "vendor.sig"))
	if err != nil {
		return "", err
	}
	if !ed25519.Verify(ed25519.PublicKey(key), message, sig) {
		return "", errors.New("vendor signature verification failed")
	}
	stream, err := openBoundedArchiveContext(ctx, snapshot, maxArchiveSize+maxTarOverheadBytes+maxVendorMetadata)
	if err != nil {
		return "", err
	}
	defer stream.Close()
	header, err := stream.tar.Next()
	if err != nil {
		return "", err
	}
	if header.Name != "vendor-manifest.json" || header.Typeflag != tar.TypeReg || header.Size < 1 || header.Size > maxVendorMetadata {
		return "", errors.New("invalid vendor manifest entry")
	}
	data, err := io.ReadAll(io.LimitReader(stream.tar, maxVendorMetadata+1))
	if err != nil || int64(len(data)) != header.Size {
		return "", errors.New("incomplete vendor manifest")
	}
	var m VendorArtifactManifest
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&m); err != nil {
		return "", err
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return "", errors.New("trailing vendor manifest data")
	}
	if err := validateVendorManifest(m); err != nil {
		return "", err
	}
	if m.SourceLockSHA256 != source {
		return "", errors.New("source composer.lock differs from vendor artifact")
	}
	dir, err := os.MkdirTemp("", "toolbox-vendor-verified-*")
	if err != nil {
		return "", err
	}
	complete := false
	defer func() {
		if !complete {
			_ = os.RemoveAll(dir)
		}
	}()
	root, err := os.OpenRoot(dir)
	if err != nil {
		return "", err
	}
	defer root.Close()
	for _, entry := range m.Files {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		header, err := stream.tar.Next()
		if err != nil {
			return "", err
		}
		if header.Name != entry.Path || header.Typeflag != tar.TypeReg || header.Size != entry.Size || header.Mode != int64(entry.Mode) {
			return "", errors.New("vendor archive entry differs from manifest")
		}
		rel := filepath.FromSlash(entry.Path)
		if err := root.MkdirAll(filepath.Dir(rel), 0700); err != nil {
			return "", err
		}
		file, err := root.OpenFile(rel, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return "", err
		}
		h := sha256.New()
		_, err = io.CopyN(io.MultiWriter(file, h), contextBundleReader{ctx: ctx, reader: stream.tar}, entry.Size)
		if err == nil && hex.EncodeToString(h.Sum(nil)) != entry.SHA256 {
			err = errors.New("vendor content hash mismatch")
		}
		if err == nil {
			err = file.Chmod(os.FileMode(entry.Mode))
		}
		if err == nil {
			err = file.Sync()
		}
		if err := errors.Join(err, file.Close()); err != nil {
			return "", err
		}
	}
	if _, err := stream.tar.Next(); err != io.EOF {
		return "", errors.New("unexpected vendor archive entry")
	}
	if err := stream.finish(); err != nil {
		return "", err
	}
	if err := validateVendorInventory(root); err != nil {
		return "", err
	}
	complete = true
	return dir, nil
}
