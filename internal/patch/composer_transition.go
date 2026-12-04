package patch

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
)

// VendorBuildInput is trusted release-builder input, never a request from a
// customer or an instruction embedded in an artifact. SourceRoot is the
// prepared production dependency tree of the pinned source release.
type VendorBuildInput struct {
	SourceRoot  string
	ArtifactDir string
}

type ComposerTransition struct {
	SourceTreeSHA256 string `json:"source_tree_sha256"`
	TargetTreeSHA256 string `json:"target_tree_sha256"`
}

func collectVendorFiles(ctx context.Context, root *os.Root) ([]VendorFile, error) {
	if err := validateVendorInventory(root); err != nil {
		return nil, err
	}
	var files []VendorFile
	var total int64
	add := func(name string) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if !vendorPathAllowed(name) || len(files) >= maxArchiveFiles-1 {
			return fmt.Errorf("unsafe or excessive vendor path %q", name)
		}
		local := filepath.FromSlash(name)
		info, err := root.Lstat(local)
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() || info.Size() < 0 || info.Size() > maxComponentFileSize || info.Size() > maxArchiveSize-total ||
			info.Mode()&(os.ModeSetuid|os.ModeSetgid|os.ModeSticky) != 0 {
			return fmt.Errorf("invalid vendor file %q", name)
		}
		hash, size, err := backupFileDigest(root, local)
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
		files = append(files, VendorFile{Path: name, Size: size, SHA256: hash, Mode: mode})
		total += size
		return nil
	}
	for _, name := range []string{"composer.json", "composer.lock"} {
		if err := add(name); err != nil {
			return nil, err
		}
	}
	info, err := root.Lstat("vendor")
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, errors.New("vendor must be a real directory")
	}
	if err := fs.WalkDir(root.FS(), "vendor", func(p string, e fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if e.IsDir() {
			return nil
		}
		return add(p)
	}); err != nil {
		return nil, err
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Path < files[j].Path })
	if err := validateVendorManifest(VendorArtifactManifest{FormatVersion: 1, SourceLockSHA256: strings.Repeat("0", 64), Files: files}); err != nil {
		return nil, err
	}
	return files, nil
}

func vendorTreeDigest(files []VendorFile) (string, error) {
	data, err := json.Marshal(files)
	if err != nil {
		return "", err
	}
	if int64(len(data)) > maxVendorMetadata {
		return "", errors.New("vendor inventory exceeds metadata limit")
	}
	return CalculateSHA256(data), nil
}

func verifyComposerTree(root *os.Root, expected string) error {
	if runtime.GOOS != "linux" {
		return errors.New("Composer transition execution requires Linux")
	}
	files, err := collectVendorFiles(context.Background(), root)
	if err != nil {
		return err
	}
	digest, err := vendorTreeDigest(files)
	if err != nil {
		return err
	}
	if digest != expected {
		return errors.New("Composer dependency tree differs from approved release")
	}
	return nil
}

func validateComposerTransition(m PatchManifest) error {
	if m.Composer == nil {
		return nil
	}
	if m.FormatVersion != 2 || !canonicalDigest(m.Composer.SourceTreeSHA256) || !canonicalDigest(m.Composer.TargetTreeSHA256) ||
		m.Composer.SourceTreeSHA256 == m.Composer.TargetTreeSHA256 {
		return errors.New("invalid Composer transition identity")
	}
	changed := false
	for _, file := range m.Files {
		if file.Path == "composer.json" || file.Path == "composer.lock" {
			if file.Status != "M" {
				return errors.New("Composer transition requires existing source and target metadata")
			}
			changed = true
		}
	}
	if !changed {
		return errors.New("Composer transition requires a dependency metadata change")
	}
	return nil
}

// prepareVendorTransition binds the verified target artifact and prepared
// source vendor tree to the exact Git release commits. The component archive
// carries ordinary A/M/D entries, so the existing backup and recovery logic
// protects changed and removed dependencies without a second apply engine.
func prepareVendorTransition(ctx context.Context, plan ComponentRepositoryPlan, input VendorBuildInput, publicKey string) (ComposerTransition, []PatchFile, map[string]componentBlob, func(), error) {
	var zero ComposerTransition
	if runtime.GOOS != "linux" || (plan.Name != "baadbaan" && plan.Name != "technical") || !filepath.IsAbs(input.SourceRoot) || !filepath.IsAbs(input.ArtifactDir) {
		return zero, nil, nil, nil, errors.New("Linux application component and absolute prepared vendor paths required")
	}
	source, err := os.OpenRoot(input.SourceRoot)
	if err != nil {
		return zero, nil, nil, nil, err
	}
	defer source.Close()
	before, err := collectVendorFiles(ctx, source)
	if err != nil {
		return zero, nil, nil, nil, err
	}
	targetPath, err := ExtractVendorArtifact(ctx, input.ArtifactDir, filepath.Join(input.SourceRoot, "composer.lock"), publicKey)
	if err != nil {
		return zero, nil, nil, nil, err
	}
	cleanup := func() { _ = os.RemoveAll(targetPath) }
	success := false
	defer func() {
		if !success {
			cleanup()
		}
	}()
	target, err := os.OpenRoot(targetPath)
	if err != nil {
		return zero, nil, nil, nil, err
	}
	defer target.Close()
	after, err := collectVendorFiles(ctx, target)
	if err != nil {
		return zero, nil, nil, nil, err
	}
	index := func(files []VendorFile) map[string]VendorFile {
		out := map[string]VendorFile{}
		for _, file := range files {
			out[file.Path] = file
		}
		return out
	}
	old, newFiles := index(before), index(after)
	for _, name := range []string{"composer.json", "composer.lock"} {
		from, err := hashGitFileAtCommitContext(ctx, plan.RepoPath, plan.FromCommit, name)
		if err != nil {
			return zero, nil, nil, nil, err
		}
		to, err := hashGitFileAtCommitContext(ctx, plan.RepoPath, plan.ToCommit, name)
		if err != nil {
			return zero, nil, nil, nil, err
		}
		if old[name].SHA256 != from || newFiles[name].SHA256 != to {
			return zero, nil, nil, nil, fmt.Errorf("prepared Composer metadata does not match pinned releases: %q", name)
		}
	}
	from, err := vendorTreeDigest(before)
	if err != nil {
		return zero, nil, nil, nil, err
	}
	to, err := vendorTreeDigest(after)
	if err != nil {
		return zero, nil, nil, nil, err
	}
	var paths []string
	for name := range old {
		if strings.HasPrefix(name, "vendor/") {
			paths = append(paths, name)
		}
	}
	for name := range newFiles {
		if strings.HasPrefix(name, "vendor/") {
			if _, ok := old[name]; !ok {
				paths = append(paths, name)
			}
		}
	}
	sort.Strings(paths)
	var changes []PatchFile
	blobs := map[string]componentBlob{}
	for _, name := range paths {
		a, aok := old[name]
		z, zok := newFiles[name]
		if aok && zok && a == z {
			continue
		}
		entry := PatchFile{Path: name}
		switch {
		case !aok:
			entry.Status = "A"
		case !zok:
			entry.Status = "D"
		default:
			entry.Status = "M"
		}
		if aok {
			entry.SourceSHA256 = a.SHA256
			entry.SourceMode = a.Mode
		}
		if zok {
			entry.SHA256 = z.SHA256
			entry.Mode = z.Mode
			blobs[name] = componentBlob{size: z.Size, mode: int64(z.Mode), preparedRoot: targetPath, preparedPath: name}
		}
		changes = append(changes, entry)
	}
	success = true
	return ComposerTransition{SourceTreeSHA256: from, TargetTreeSHA256: to}, changes, blobs, cleanup, nil
}

func writePreparedVendorBlob(ctx context.Context, w io.Writer, blob componentBlob) (string, error) {
	root, err := os.OpenRoot(blob.preparedRoot)
	if err != nil {
		return "", err
	}
	defer root.Close()
	name := filepath.FromSlash(blob.preparedPath)
	info, err := root.Lstat(name)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() || info.Size() != blob.size {
		return "", errors.New("prepared vendor blob changed")
	}
	f, err := root.Open(name)
	if err != nil {
		return "", err
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil {
		return "", err
	}
	if !os.SameFile(info, opened) || opened.Size() != blob.size {
		return "", errors.New("prepared vendor blob changed during open")
	}
	h := sha256.New()
	reader := contextBundleReader{ctx: ctx, reader: f}
	if _, err := io.CopyN(io.MultiWriter(w, h), reader, blob.size); err != nil {
		return "", err
	}
	var extra [1]byte
	if n, err := reader.Read(extra[:]); n != 0 || err != io.EOF {
		return "", errors.New("prepared vendor blob size changed")
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
