package patch

import (
	"archive/tar"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/atenamir/update-toolbox-v2/internal/runtimeconfig"
	"github.com/atenamir/update-toolbox-v2/internal/selfupdate"
)

const (
	selfUpdateManifestPath  = "self-update/release.json"
	selfUpdateCandidatePath = "self-update/update-toolbox"
	selfUpdateSignaturePath = "self-update/release.sig"
)

type BundleArtifact struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
}

// BundleSelfUpdate describes independently signed binary artifacts carried by
// an authenticated outer bundle. The independent signature remains mandatory.
type BundleSelfUpdate struct {
	Manifest  BundleArtifact `json:"manifest"`
	Candidate BundleArtifact `json:"candidate"`
	Signature BundleArtifact `json:"signature"`
}

type SelfUpdateBuildInput struct {
	ManifestPath  string
	CandidatePath string
	SignaturePath string
}

func expectedSelfUpdateArtifacts() []struct {
	name string
	max  int64
} {
	return []struct {
		name string
		max  int64
	}{
		{selfUpdateManifestPath, 4096},
		{selfUpdateCandidatePath, selfupdate.MaxBinarySize},
		{selfUpdateSignaturePath, ed25519.SignatureSize},
	}
}

func copyBundleArtifact(ctx context.Context, source, destination, archivePath string, max int64) (BundleArtifact, error) {
	var empty BundleArtifact
	info, err := os.Lstat(source)
	if err != nil || !info.Mode().IsRegular() || info.Size() < 1 || info.Size() > max {
		return empty, fmt.Errorf("invalid self-update artifact %q", archivePath)
	}
	in, err := os.Open(source)
	if err != nil {
		return empty, err
	}
	defer in.Close()
	opened, err := in.Stat()
	if err != nil || !os.SameFile(info, opened) {
		return empty, errors.New("self-update artifact identity changed")
	}
	out, err := os.OpenFile(destination, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return empty, err
	}
	hasher := sha256.New()
	_, copyErr := io.CopyN(io.MultiWriter(out, hasher), contextBundleReader{ctx: ctx, reader: in}, info.Size())
	var extra [1]byte
	extraCount, readErr := 0, error(nil)
	if copyErr == nil {
		extraCount, readErr = in.Read(extra[:])
	}
	if copyErr == nil {
		copyErr = out.Sync()
	}
	closeErr := out.Close()
	if copyErr != nil || closeErr != nil || extraCount != 0 || readErr != io.EOF {
		return empty, errors.Join(copyErr, closeErr, errors.New("self-update artifact changed while bundling"))
	}
	return BundleArtifact{Path: archivePath, SHA256: hex.EncodeToString(hasher.Sum(nil)), Size: info.Size()}, nil
}

func prepareBundleSelfUpdate(ctx context.Context, stage string, toolbox BundleComponent, target *runtimeconfig.Target, publicKey string, input *SelfUpdateBuildInput) (*BundleSelfUpdate, error) {
	if input == nil {
		return nil, nil
	}
	if target == nil || target.OS != "linux" || publicKey == "" {
		return nil, errors.New("self-update artifacts require a signed Linux target")
	}
	dir := filepath.Join(stage, "self-update")
	if err := os.Mkdir(dir, 0700); err != nil {
		return nil, err
	}
	sources := []string{input.ManifestPath, input.CandidatePath, input.SignaturePath}
	artifacts := make([]BundleArtifact, 0, 3)
	for i, spec := range expectedSelfUpdateArtifacts() {
		artifact, err := copyBundleArtifact(ctx, sources[i], filepath.Join(stage, filepath.FromSlash(spec.name)), spec.name, spec.max)
		if err != nil {
			return nil, err
		}
		artifacts = append(artifacts, artifact)
	}
	release, err := selfupdate.ReadRelease(filepath.Join(stage, filepath.FromSlash(selfUpdateManifestPath)))
	if err != nil {
		return nil, err
	}
	if release.From != toolbox.FromVersion || release.To != toolbox.ToVersion {
		return nil, errors.New("self-update release does not match Toolbox component transition")
	}
	if artifacts[1].SHA256 != release.SHA256 {
		return nil, errors.New("self-update candidate digest mismatch")
	}
	signature, err := ReadSignature(filepath.Join(stage, filepath.FromSlash(selfUpdateSignaturePath)))
	if err != nil {
		return nil, err
	}
	if err := selfupdate.Verify(release, release.From, target.OS, target.Arch, publicKey, signature); err != nil {
		return nil, err
	}
	return &BundleSelfUpdate{Manifest: artifacts[0], Candidate: artifacts[1], Signature: artifacts[2]}, nil
}

func validateBundleSelfUpdateMetadata(value *BundleSelfUpdate, components []BundleComponent) (int64, error) {
	if value == nil {
		return 0, nil
	}
	toolboxFound := false
	for _, component := range components {
		if component.Name == "toolbox" {
			toolboxFound = true
		}
	}
	if !toolboxFound {
		return 0, errors.New("self-update artifacts require a changed Toolbox component")
	}
	actual := []BundleArtifact{value.Manifest, value.Candidate, value.Signature}
	var total int64
	for i, spec := range expectedSelfUpdateArtifacts() {
		artifact := actual[i]
		digest, err := hex.DecodeString(artifact.SHA256)
		if artifact.Path != spec.name || err != nil || len(digest) != sha256.Size || hex.EncodeToString(digest) != artifact.SHA256 || artifact.Size < 1 || artifact.Size > spec.max {
			return 0, fmt.Errorf("invalid bundled self-update artifact %q", artifact.Path)
		}
		total += artifact.Size
	}
	return total, nil
}

func writeBundleSelfUpdate(ctx context.Context, tw *tar.Writer, stage string, value *BundleSelfUpdate) error {
	if value == nil {
		return nil
	}
	for _, artifact := range []BundleArtifact{value.Manifest, value.Candidate, value.Signature} {
		file, err := os.Open(filepath.Join(stage, filepath.FromSlash(artifact.Path)))
		if err != nil {
			return err
		}
		if err := tw.WriteHeader(&tar.Header{Name: artifact.Path, Mode: 0600, Size: artifact.Size, Typeflag: tar.TypeReg}); err != nil {
			_ = file.Close()
			return err
		}
		hasher := sha256.New()
		_, copyErr := io.CopyN(io.MultiWriter(tw, hasher), contextBundleReader{ctx: ctx, reader: file}, artifact.Size)
		var extra [1]byte
		extraCount, readErr := 0, error(nil)
		if copyErr == nil {
			extraCount, readErr = file.Read(extra[:])
		}
		closeErr := file.Close()
		if copyErr != nil || closeErr != nil || extraCount != 0 || readErr != io.EOF || hex.EncodeToString(hasher.Sum(nil)) != artifact.SHA256 {
			return errors.Join(copyErr, closeErr, errors.New("self-update artifact changed while packaging"))
		}
	}
	return nil
}

func verifyBundleSelfUpdateEntries(tr *tar.Reader, value *BundleSelfUpdate) error {
	if value == nil {
		return nil
	}
	for _, artifact := range []BundleArtifact{value.Manifest, value.Candidate, value.Signature} {
		hdr, err := tr.Next()
		if err != nil {
			return err
		}
		if hdr.Name != artifact.Path || hdr.Typeflag != tar.TypeReg || hdr.Size != artifact.Size {
			return fmt.Errorf("unexpected self-update entry %q", hdr.Name)
		}
		hasher := sha256.New()
		if _, err := io.CopyN(hasher, tr, artifact.Size); err != nil {
			return err
		}
		if hex.EncodeToString(hasher.Sum(nil)) != artifact.SHA256 {
			return fmt.Errorf("self-update hash mismatch for %q", artifact.Path)
		}
	}
	return nil
}

func extractBundleSelfUpdateEntries(tr *tar.Reader, stage string, value *BundleSelfUpdate) error {
	if value == nil {
		return nil
	}
	if err := os.Mkdir(filepath.Join(stage, "self-update"), 0700); err != nil {
		return err
	}
	for _, artifact := range []BundleArtifact{value.Manifest, value.Candidate, value.Signature} {
		hdr, err := tr.Next()
		if err != nil {
			return err
		}
		if hdr.Name != artifact.Path || hdr.Typeflag != tar.TypeReg || hdr.Size != artifact.Size {
			return fmt.Errorf("unexpected self-update entry %q", hdr.Name)
		}
		out, err := os.OpenFile(filepath.Join(stage, filepath.FromSlash(artifact.Path)), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return err
		}
		hasher := sha256.New()
		_, copyErr := io.CopyN(io.MultiWriter(out, hasher), tr, artifact.Size)
		if copyErr == nil {
			copyErr = out.Sync()
		}
		closeErr := out.Close()
		if copyErr != nil || closeErr != nil {
			return errors.Join(copyErr, closeErr)
		}
		if hex.EncodeToString(hasher.Sum(nil)) != artifact.SHA256 {
			return fmt.Errorf("self-update hash mismatch for %q", artifact.Path)
		}
	}
	return nil
}
