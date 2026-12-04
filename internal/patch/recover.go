package patch

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// =============== RecoverPatchToCopy restores an updated lab installation ===============
// =============== into a new directory without modifying the original ================
func RecoverPatchToCopy(
	installDir, backupDir string,
) (string, error) {
	return RecoverPatchToCopyWithPolicy(installDir, backupDir, nil)
}

func RecoverPatchToCopyWithPolicy(installDir, backupDir string, extra []string) (string, error) {
	if strings.TrimSpace(installDir) == "" ||
		strings.TrimSpace(backupDir) == "" {
		return "", fmt.Errorf("installation and backup paths are required")
	}

	// Recover from a private, independently verified snapshot, never mutable source paths.
	snapshotDir, err := snapshotBackup(backupDir)
	if err != nil {
		return "", fmt.Errorf("snapshot recovery backup: %w", err)
	}
	defer os.RemoveAll(snapshotDir)
	modes := make(map[string]uint32)
	entries := make(map[string]BackupIntegrityFile)
	var directories []BackupIntegrityDirectory
	manifest, err := readVerifiedBackupMetadata(snapshotDir, entries, &directories, modes)
	if err != nil {
		return "", fmt.Errorf("verify recovery snapshot: %w", err)
	}

	if err := ValidateProtectedManifest(manifest, extra); err != nil {
		return "", err
	}

	for _, file := range manifest.Files {
		if strings.EqualFold(file.Path, "version.txt") {
			return "", fmt.Errorf("reserved recovery path %q", file.Path)
		}
	}

	//============== Reject symlinks and unsupported entries in the lab install ==================
	if err := checkInstallationFiles(installDir); err != nil {
		return "", fmt.Errorf("check installation: %w", err)
	}

	backupFilesPath := filepath.Join(snapshotDir, "files")
	needsBackupFiles := false
	for _, file := range manifest.Files {
		if file.Status == "M" || file.Status == "D" {
			needsBackupFiles = true
			break
		}
	}

	//============ Empty backups (or patches containing only additions) ================
	//============ do not require the files directory =============
	var backup *os.Root
	if needsBackupFiles {
		if err := checkInstallationFiles(backupFilesPath); err != nil {
			return "", fmt.Errorf("check backup files: %w", err)
		}

		backup, err = os.OpenRoot(backupFilesPath)
		if err != nil {
			return "", fmt.Errorf("open backup files: %w", err)
		}
		defer backup.Close()
	}

	workDir, err := os.MkdirTemp("", "toolbox-recover-*")
	if err != nil {
		return "", fmt.Errorf("create recovery workspace: %w", err)
	}

	complete := false
	defer func() {
		if !complete {
			_ = os.RemoveAll(workDir)
		}
	}()

	recoveredDir := filepath.Join(workDir, "installation")
	if err := copyInstallationSnapshot(installDir, recoveredDir); err != nil {
		return "", fmt.Errorf("copy installation: %w", err)
	}

	recovered, err := os.OpenRoot(recoveredDir)
	if err != nil {
		return "", fmt.Errorf("open recovery copy: %w", err)
	}
	defer recovered.Close()
	// Validate the installation copy actually used for recovery, not an
	// earlier view of the mutable source tree.
	versionData, err := readBackupRegularFile(recovered, "version.txt", 4096)
	if err != nil {
		return "", fmt.Errorf("read installed version: %w", err)
	}
	if strings.TrimSpace(string(versionData)) != manifest.ToVersion {
		return "", fmt.Errorf("recovery requires installed version %q", manifest.ToVersion)
	}
	if manifest.Composer != nil {
		if err := verifyComposerTree(recovered, manifest.Composer.TargetTreeSHA256); err != nil {
			return "", err
		}
	}
	if err := checkRecoveryTargets(recovered, backup, manifest); err != nil {
		return "", fmt.Errorf("recovery preflight: %w", err)
	}

	plan, err := planPathTransitions(recovered, manifest.Files, true)
	if err != nil {
		return "", err
	}
	if err := plan.remove(recovered); err != nil {
		return "", err
	}
	for _, file := range manifest.Files {
		relativePath, err := filepath.Localize(file.Path)
		if err != nil {
			return "", fmt.Errorf("localize %q: %w", file.Path, err)
		}

		switch file.Status {
		case "M", "D":
			mode, ok := modes[file.Path]
			if !ok {
				mode = 0600 // legacy lab backup without permission metadata
			}
			if err := restoreBackupFile(
				backup, recovered, relativePath, entries[file.Path], os.FileMode(mode),
			); err != nil {
				return "", fmt.Errorf(
					"restore %q: %w",
					file.Path, err,
				)
			}
		}
	}

	// Directory-to-file compensation recreates the old directory tree.
	// Restore its original local metadata after all children are populated.
	for _, entry := range directories {
		dir, err := recovered.Open(filepath.FromSlash(entry.Path))
		if err != nil {
			return "", err
		}
		err = applyOwnership(dir, entry.Owner)
		if err == nil {
			err = dir.Chmod(os.FileMode(entry.Mode))
		}
		closeErr := dir.Close()
		if err != nil {
			return "", err
		}
		if closeErr != nil {
			return "", closeErr
		}
	}
	if manifest.Composer != nil {
		if err := verifyComposerTree(recovered, manifest.Composer.SourceTreeSHA256); err != nil {
			return "", err
		}
	}
	//============ Change version only after restoring all files ====================
	if err := recovered.WriteFile(
		"version.txt",
		[]byte(manifest.FromVersion+"\n"),
		0644,
	); err != nil {
		return "", fmt.Errorf("restore version: %w", err)
	}

	complete = true
	return recoveredDir, nil
}

// ============ checkRecoveryTargets ensures the installed files match ===================
// ============ the patch and that all required backup files exist ===================
func checkRecoveryTargets(
	installed *os.Root,
	backup *os.Root,
	manifest PatchManifest,
) error {
	for _, file := range manifest.Files {
		relativePath, err := filepath.Localize(file.Path)
		if err != nil {
			return err
		}

		switch file.Status {
		case "A", "M":
			info, err := installed.Lstat(relativePath)
			if err != nil {
				return fmt.Errorf("inspect %q: %w", file.Path, err)
			}
			if !info.Mode().IsRegular() {
				return fmt.Errorf("not a regular file: %q", file.Path)
			}

			currentHash, err := hashRootFile(installed, relativePath)
			if err != nil {
				return fmt.Errorf("hash %q: %w", file.Path, err)
			}

			if manifest.FormatVersion == 2 && runtime.GOOS != "windows" && uint32(info.Mode().Perm())&0100 != targetPatchMode(file)&0100 {
				return fmt.Errorf("installed executable mode changed since patch: %q", file.Path)
			}
			if currentHash != file.SHA256 {
				return fmt.Errorf(
					"installed file changed since patch: %q",
					file.Path,
				)
			}

		}

		if file.Status == "M" || file.Status == "D" {
			if backup == nil {
				return fmt.Errorf("backup files are missing")
			}

			info, err := backup.Lstat(relativePath)
			if err != nil {
				return fmt.Errorf(
					"missing backup file %q: %w",
					file.Path, err,
				)
			}
			if !info.Mode().IsRegular() {
				return fmt.Errorf(
					"backup is not a regular file: %q",
					file.Path,
				)
			}
		}
	}

	return nil
}

// ============= hashRootFile calculates the SHA256 of an installed file ====================
func hashRootFile(root *os.Root, relativePath string) (string, error) {
	digest, _, err := backupFileDigest(root, relativePath)
	return digest, err
}

// ================ restoreBackupFile copies one old file back into ===================
// ================ the recovered installation =================
func restoreBackupFile(
	backup *os.Root,
	installed *os.Root,
	relativePath string,
	expected BackupIntegrityFile,
	mode os.FileMode,
) error {
	info, err := backup.Lstat(relativePath)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("backup is not a regular file")
	}

	source, err := backup.Open(relativePath)
	if err != nil {
		return err
	}
	defer source.Close()

	openedInfo, err := source.Stat()
	if err != nil {
		return err
	}
	if !openedInfo.Mode().IsRegular() || !os.SameFile(info, openedInfo) || openedInfo.Size() != info.Size() || openedInfo.Size() != expected.Size || expected.Size < 0 || expected.Size > maxBackupSnapshotBytes {
		return fmt.Errorf("backup identity or size mismatch")
	}

	if err := installed.MkdirAll(
		filepath.Dir(relativePath),
		0755,
	); err != nil {
		return err
	}

	if existing, err := installed.Lstat(relativePath); err == nil {
		if !existing.Mode().IsRegular() {
			return fmt.Errorf("destination is not a regular file")
		}
	} else if !os.IsNotExist(err) {
		return err
	}

	target, err := installed.OpenFile(
		relativePath,
		os.O_WRONLY|os.O_CREATE|os.O_TRUNC,
		0600,
	)
	if err != nil {
		return err
	}

	h := sha256.New()
	_, copyErr := io.CopyN(io.MultiWriter(target, h), source, expected.Size)
	if copyErr == nil {
		var extra [1]byte
		if n, err := source.Read(extra[:]); n != 0 || err != io.EOF {
			copyErr = fmt.Errorf("backup changed during restore")
		} else if hex.EncodeToString(h.Sum(nil)) != expected.SHA256 {
			copyErr = fmt.Errorf("restored bytes do not match verified backup hash")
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

	if copyErr != nil {
		return copyErr
	}

	return closeErr
}
