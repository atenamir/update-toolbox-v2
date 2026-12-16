package patch

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"sort"
	"strings"

	"github.com/atenamir/update-toolbox-v2/internal/runtimeconfig"
)

// ApplyPatchInPlaceWithBackup mutates a fenced installation only after an
// operation-bound durable backup has been independently verified. The caller
// owns the update journal and writer fence for the entire call.
func ApplyPatchInPlaceWithBackup(ctx context.Context, archivePath, installDir, backupDir string, extra []string) error {
	if ctx == nil {
		return errors.New("context required")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if runtime.GOOS != "linux" {
		return errors.New("in-place patch deployment requires Linux")
	}
	if err := checkInstallationFiles(installDir); err != nil {
		return err
	}
	manifest, err := ReadVerifiedPatchManifestContext(ctx, archivePath)
	if err != nil {
		return fmt.Errorf("verify patch: %w", err)
	}
	if err := ValidateProtectedManifest(manifest, extra); err != nil {
		return err
	}
	if manifest.Target == nil {
		return errors.New("production patch requires an explicit target")
	}
	if err := runtimeconfig.Compatible(*manifest.Target, runtimeconfig.DetectHost()); err != nil {
		return err
	}
	backupSnapshot, err := snapshotBackup(backupDir)
	if err != nil {
		return fmt.Errorf("verify durable code backup: %w", err)
	}
	defer os.RemoveAll(backupSnapshot)
	backupManifest, err := readVerifiedBackupManifest(backupSnapshot)
	if err != nil {
		return err
	}
	if !reflect.DeepEqual(manifest, backupManifest) {
		return errors.New("durable code backup does not match component patch")
	}
	if err := CheckInstalledVersion(manifest, filepath.Join(installDir, "version.txt")); err != nil {
		return err
	}
	installed, err := os.OpenRoot(installDir)
	if err != nil {
		return err
	}
	defer installed.Close()
	if err := checkApplyTargets(installed, manifest); err != nil {
		return err
	}
	if err := applyArchiveFiles(installed, archivePath, manifest); err != nil {
		return fmt.Errorf("apply patch files: %w", err)
	}
	if manifest.Composer != nil {
		if err := verifyComposerTree(installed, manifest.Composer.TargetTreeSHA256); err != nil {
			return err
		}
	}
	if err := writeVersionAtomic(installed, manifest.ToVersion); err != nil {
		return fmt.Errorf("publish target version: %w", err)
	}
	digest, err := HashBundleSnapshot(ctx, archivePath)
	if err != nil {
		return err
	}
	return VerifyInstallationTransition(ctx, archivePath, digest, installDir, extra, true)
}

// RecoverPatchInPlaceWithPolicy restores source bytes from an immutable
// private snapshot of the durable backup. It accepts both a fully applied tree
// and a crash at any point in file deployment, and is safe to retry.
func RecoverPatchInPlaceWithPolicy(installDir, backupDir string, extra []string) error {
	if runtime.GOOS != "linux" {
		return errors.New("in-place patch recovery requires Linux")
	}
	if err := checkInstallationFiles(installDir); err != nil {
		return err
	}
	snapshot, err := snapshotBackup(backupDir)
	if err != nil {
		return fmt.Errorf("snapshot durable code backup: %w", err)
	}
	defer os.RemoveAll(snapshot)
	entries := map[string]BackupIntegrityFile{}
	modes := map[string]uint32{}
	var directories []BackupIntegrityDirectory
	var created []string
	manifest, err := readVerifiedBackupMetadataExtended(snapshot, entries, &directories, &created, modes)
	if err != nil {
		return err
	}
	if err := ValidateProtectedManifest(manifest, extra); err != nil {
		return err
	}
	installed, err := os.OpenRoot(installDir)
	if err != nil {
		return err
	}
	defer installed.Close()
	versionData, err := readBackupRegularFile(installed, "version.txt", 4096)
	if err != nil {
		return err
	}
	current := strings.TrimSpace(string(versionData))
	if current != manifest.FromVersion && current != manifest.ToVersion {
		return fmt.Errorf("installed version is outside recovery transition")
	}
	backup, err := os.OpenRoot(filepath.Join(snapshot, "files"))
	if err != nil {
		if len(entries) != 0 || !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		backup = nil
	}
	if backup != nil {
		defer backup.Close()
	}
	if err := removePartialPatchState(installed, manifest, directories, created); err != nil {
		return err
	}
	sort.Slice(created, func(i, j int) bool { return len(created[i]) > len(created[j]) })
	for i := 0; i < len(created); i++ {
		// CreatedDirs are stored deepest-first. Iterate in that order; Remove
		// refuses a nonempty directory, preserving unknown customer data.
		name := filepath.FromSlash(created[i])
		if err := installed.Remove(name); err != nil {
			if !errors.Is(err, fs.ErrNotExist) {
				return fmt.Errorf("remove patch-created directory %q: %w", created[i], err)
			}
		} else if err := syncRootAncestors(installed, filepath.Dir(name)); err != nil {
			return err
		}
	}
	sort.Slice(directories, func(i, j int) bool { return len(directories[i].Path) < len(directories[j].Path) })
	for _, directory := range directories {
		if err := installed.MkdirAll(filepath.FromSlash(directory.Path), 0700); err != nil {
			return err
		}
	}
	for _, file := range manifest.Files {
		if file.Status != "M" && file.Status != "D" {
			continue
		}
		entry, ok := entries[file.Path]
		if !ok || backup == nil {
			return fmt.Errorf("missing verified backup entry %q", file.Path)
		}
		mode, ok := modes[file.Path]
		if !ok {
			return fmt.Errorf("missing original mode for %q", file.Path)
		}
		if err := restoreBackupFileAtomic(backup, installed, filepath.FromSlash(file.Path), entry, os.FileMode(mode)); err != nil {
			return fmt.Errorf("restore %q: %w", file.Path, err)
		}
	}
	for i := len(directories) - 1; i >= 0; i-- {
		directory, err := installed.Open(filepath.FromSlash(directories[i].Path))
		if err != nil {
			return err
		}
		err = applyOwnership(directory, directories[i].Owner)
		if err == nil {
			err = directory.Chmod(os.FileMode(directories[i].Mode))
		}
		closeErr := directory.Close()
		if err := errors.Join(err, closeErr); err != nil {
			return err
		}
	}
	if manifest.Composer != nil {
		if err := verifyComposerTree(installed, manifest.Composer.SourceTreeSHA256); err != nil {
			return err
		}
	}
	if err := writeVersionAtomic(installed, manifest.FromVersion); err != nil {
		return err
	}
	return verifyRecoveredSource(installed, manifest)
}

func removePartialPatchState(root *os.Root, manifest PatchManifest, directories []BackupIntegrityDirectory, created []string) error {
	allowed := map[string]bool{}
	for _, file := range manifest.Files {
		allowed[file.Path] = true
	}
	for _, directory := range directories {
		allowed[directory.Path] = true
	}
	for _, directory := range created {
		allowed[directory] = true
	}
	var paths []string
	for _, file := range manifest.Files {
		paths = append(paths, file.Path)
	}
	sort.Slice(paths, func(i, j int) bool { return len(paths[i]) < len(paths[j]) })
	var roots []string
	for _, name := range paths {
		covered := false
		for _, parent := range roots {
			if name == parent || strings.HasPrefix(name, parent+"/") {
				covered = true
				break
			}
		}
		if !covered {
			roots = append(roots, name)
		}
	}
	for _, name := range roots {
		local := filepath.FromSlash(name)
		info, err := root.Lstat(local)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		if info.IsDir() {
			err = fs.WalkDir(root.FS(), name, func(path string, entry fs.DirEntry, walkErr error) error {
				if walkErr != nil {
					return walkErr
				}
				if entry.Type()&os.ModeSymlink != 0 || !entry.IsDir() && !entry.Type().IsRegular() {
					return fmt.Errorf("unsupported recovery entry %q", path)
				}
				if path != name && !allowed[filepath.ToSlash(path)] {
					return fmt.Errorf("untracked recovery entry %q", path)
				}
				return nil
			})
			if err != nil {
				return err
			}
			if err := root.RemoveAll(local); err != nil {
				return err
			}
			if err := syncRootAncestors(root, filepath.Dir(local)); err != nil {
				return err
			}
			continue
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("unsupported recovery target %q", name)
		}
		if err := root.Remove(local); err != nil {
			return err
		}
		if err := syncRootAncestors(root, filepath.Dir(local)); err != nil {
			return err
		}
	}
	return nil
}

func restoreBackupFileAtomic(backup, installed *os.Root, relative string, expected BackupIntegrityFile, mode os.FileMode) error {
	source, err := backup.Open(relative)
	if err != nil {
		return err
	}
	defer source.Close()
	info, err := source.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() != expected.Size {
		return errors.New("backup entry identity mismatch")
	}
	if err := installed.MkdirAll(filepath.Dir(relative), 0755); err != nil {
		return err
	}
	name, target, err := createRootTemp(installed, filepath.Dir(relative))
	if err != nil {
		return err
	}
	defer installed.Remove(name)
	hash := sha256.New()
	_, copyErr := io.CopyN(io.MultiWriter(target, hash), source, expected.Size)
	if copyErr == nil {
		var extra [1]byte
		if n, err := source.Read(extra[:]); n != 0 || err != io.EOF {
			copyErr = errors.New("backup entry changed during restore")
		} else if hex.EncodeToString(hash.Sum(nil)) != expected.SHA256 {
			copyErr = errors.New("restored backup hash mismatch")
		}
	}
	if copyErr == nil {
		copyErr = applyOwnership(target, expected.Owner)
	}
	if copyErr == nil {
		copyErr = target.Chmod(mode)
	}
	if copyErr == nil {
		copyErr = target.Sync()
	}
	closeErr := target.Close()
	if err := errors.Join(copyErr, closeErr); err != nil {
		return err
	}
	if err := installed.Rename(name, relative); err != nil {
		return err
	}
	return syncRootAncestors(installed, filepath.Dir(relative))
}

func verifyRecoveredSource(root *os.Root, manifest PatchManifest) error {
	for _, file := range manifest.Files {
		local := filepath.FromSlash(file.Path)
		if file.Status == "A" {
			if _, err := root.Lstat(local); !errors.Is(err, fs.ErrNotExist) {
				return fmt.Errorf("added file remains after recovery: %q", file.Path)
			}
			continue
		}
		digest, err := hashRootFile(root, local)
		if err != nil || manifest.FormatVersion == 2 && digest != file.SourceSHA256 {
			return fmt.Errorf("recovered source mismatch: %q", file.Path)
		}
	}
	return nil
}

func createRootTemp(root *os.Root, parent string) (string, *os.File, error) {
	if parent == "" {
		parent = "."
	}
	for i := 0; i < 32; i++ {
		var random [16]byte
		if _, err := rand.Read(random[:]); err != nil {
			return "", nil, err
		}
		name := filepath.Join(parent, ".update-toolbox-"+hex.EncodeToString(random[:]))
		file, err := root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		return name, file, err
	}
	return "", nil, errors.New("cannot allocate private rooted temporary file")
}

func writeRootFileAtomic(root *os.Root, name string, data []byte, mode os.FileMode, owner *fileOwnership, replace bool) error {
	temp, file, err := createRootTemp(root, filepath.Dir(name))
	if err != nil {
		return err
	}
	defer root.Remove(temp)
	_, writeErr := file.Write(data)
	if writeErr == nil {
		writeErr = applyOwnership(file, owner)
	}
	if writeErr == nil {
		writeErr = file.Chmod(mode)
	}
	if writeErr == nil {
		writeErr = file.Sync()
	}
	closeErr := file.Close()
	if err := errors.Join(writeErr, closeErr); err != nil {
		return err
	}
	if replace {
		err = root.Rename(temp, name)
	} else {
		err = root.Link(temp, name)
		if err == nil {
			err = root.Remove(temp)
		}
	}
	if err != nil {
		return err
	}
	return syncRootAncestors(root, filepath.Dir(name))
}

func writeVersionAtomic(root *os.Root, version string) error {
	info, err := root.Lstat("version.txt")
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return errors.New("version file must be regular")
	}
	return writeRootFileAtomic(root, "version.txt", []byte(version+"\n"), info.Mode().Perm(), readOwnership(info), true)
}

func syncRootDirectory(root *os.Root, name string) error {
	if runtime.GOOS != "linux" {
		return nil
	}
	if name == "" {
		name = "."
	}
	directory, err := root.Open(name)
	if err != nil {
		return err
	}
	return errors.Join(directory.Sync(), directory.Close())
}

func syncRootAncestors(root *os.Root, name string) error {
	if runtime.GOOS != "linux" {
		return nil
	}
	if name == "" {
		name = "."
	}
	for {
		if err := syncRootDirectory(root, name); err != nil {
			return err
		}
		if name == "." {
			return nil
		}
		name = filepath.Dir(name)
	}
}
