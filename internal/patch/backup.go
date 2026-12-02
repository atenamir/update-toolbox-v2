package patch

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
)

// ====================CreateBackup saves installed files that a patch ================
// ==================== will modify or delete ================
// ================== This is a patch-level backup, not a full service backup =================
func CreateBackup(
	manifest PatchManifest,
	installDir string,
) (string, error) {
	// Preserve the existing lab API, but on Linux always use /tmp even if
	// TMPDIR points elsewhere. Customer services should pass the root explicitly.
	root := os.TempDir()
	if runtime.GOOS == "linux" {
		root = "/tmp"
	}
	return CreateBackupAt(manifest, installDir, root)
}

// CreateBackupAt creates a private, unique backup directory below backupRoot.
// The host path is validated, never read from a patch archive. On Linux the
// root is restricted to /tmp to match the deployment policy.
func CreateBackupAt(
	manifest PatchManifest,
	installDir string,
	backupRoot string,
) (string, error) {
	if backupRoot == "" || !filepath.IsAbs(backupRoot) {
		return "", fmt.Errorf("backup root must be an absolute path")
	}
	if runtime.GOOS == "linux" && filepath.Clean(backupRoot) != "/tmp" {
		return "", fmt.Errorf("Linux backup root must be /tmp")
	}
	rootInfo, err := os.Lstat(backupRoot)
	if err != nil {
		return "", fmt.Errorf("inspect backup root: %w", err)
	}
	if !rootInfo.IsDir() || rootInfo.Mode()&os.ModeSymlink != 0 {
		return "", fmt.Errorf("backup root must be a real directory")
	}

	if err := ValidatePatchManifest(manifest); err != nil {
		return "", fmt.Errorf("validate backup manifest: %w", err)
	}

	if installDir == "" {
		return "", fmt.Errorf("installation directory is required")
	}

	installed, err := os.OpenRoot(installDir)
	if err != nil {
		return "", fmt.Errorf("open installation: %w", err)
	}
	defer installed.Close()

	backupDir, err := os.MkdirTemp(backupRoot, "toolbox-backup-*")
	if err != nil {
		return "", fmt.Errorf("create backup directory: %w", err)
	}

	complete := false

	defer func() {
		if !complete {
			_ = os.RemoveAll(backupDir)
		}
	}()

	for _, file := range manifest.Files {
		switch file.Status {
		case "A":
			//=============== Newly added files do not exist in the old version ======================
			//================= Recovery uses the manifest to remove them ======================

		case "M", "D":
			if err := copyBackupFile(
				installed,
				backupDir,
				file.Path,
			); err != nil {
				return "", fmt.Errorf(
					"back up %q: %w",
					file.Path,
					err,
				)
			}

		default:
			return "", fmt.Errorf(
				"unsupported backup status %q",
				file.Status,
			)
		}
	}

	manifestPath := filepath.Join(
		backupDir,
		"manifest.json",
	)

	if err := WritePatchManifest(
		manifest,
		manifestPath,
	); err != nil {
		return "", fmt.Errorf("save backup manifest: %w", err)
	}

	if err := makeBackupIntegrityIndex(backupDir, manifest); err != nil {
		return "", fmt.Errorf("write backup integrity index: %w", err)
	}
	if err := VerifyBackupIntegrity(backupDir); err != nil {
		return "", fmt.Errorf("verify new backup integrity: %w", err)
	}

	complete = true

	return backupDir, nil
}

// =============== copyBackupFile copies one existing regular file ===================
// ================ from the installation to the backup directory =====================
func copyBackupFile(
	installed *os.Root,
	backupDir string,
	patchPath string,
) error {

	if !validPatchPath(patchPath) {
		return fmt.Errorf("unsafe backup path %q", patchPath)
	}

	relativePath, err := filepath.Localize(patchPath)
	if err != nil {
		return fmt.Errorf("localize backup path: %w", err)
	}

	info, err := installed.Lstat(relativePath)
	if err != nil {
		return fmt.Errorf("stat source file: %w", err)
	}

	if !info.Mode().IsRegular() {
		return fmt.Errorf(
			"source %q is not a regular file",
			patchPath,
		)
	}

	source, err := installed.Open(relativePath)
	if err != nil {
		return fmt.Errorf("open source file: %w", err)
	}
	defer source.Close()

	//=============== Check the opened file as well =====================
	openedInfo, err := source.Stat()
	if err != nil {
		return fmt.Errorf("stat opened source: %w", err)
	}

	if !openedInfo.Mode().IsRegular() {
		return fmt.Errorf("opened source is not a regular file")
	}

	destination := filepath.Join(
		backupDir,
		"files",
		relativePath,
	)

	if err := os.MkdirAll(
		filepath.Dir(destination),
		0700,
	); err != nil {
		return fmt.Errorf("create backup parent: %w", err)
	}

	target, err := os.OpenFile(
		destination,
		os.O_WRONLY|os.O_CREATE|os.O_EXCL,
		0600,
	)
	if err != nil {
		return fmt.Errorf("create backup file: %w", err)
	}

	_, copyErr := io.Copy(target, source)

	if copyErr == nil {
		copyErr = target.Sync()
	}

	closeErr := target.Close()

	if copyErr != nil {
		return fmt.Errorf("copy backup content: %w", copyErr)
	}

	if closeErr != nil {
		return fmt.Errorf("close backup file: %w", closeErr)
	}

	return nil
}
