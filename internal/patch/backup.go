package patch

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"syscall"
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

	backupDir, err := os.MkdirTemp(backupRoot, "toolbox-backup-*")
	if err != nil {
		return "", fmt.Errorf("create backup directory: %w", err)
	}
	if err := populatePatchBackup(manifest, installDir, backupDir, false); err != nil {
		_ = os.RemoveAll(backupDir)
		return "", err
	}
	return backupDir, nil
}

// CreateDurableBackupAt publishes an operation-bound patch backup at an exact
// persistent path. It never replaces an existing receipt or uses a volatile
// Linux directory.
func CreateDurableBackupAt(manifest PatchManifest, installDir, destination string) (string, error) {
	if destination == "" || !filepath.IsAbs(destination) || filepath.Clean(destination) != destination {
		return "", errors.New("durable backup destination must be a clean absolute path")
	}
	parent := filepath.Dir(destination)
	if runtime.GOOS == "linux" {
		for _, volatile := range []string{"/tmp", "/var/tmp", "/run", "/dev/shm"} {
			if parent == volatile || len(parent) > len(volatile) && parent[:len(volatile)+1] == volatile+string(os.PathSeparator) {
				return "", errors.New("durable backup destination must not be volatile")
			}
		}
	}
	resolved, err := filepath.EvalSymlinks(parent)
	if err != nil || resolved != parent {
		return "", errors.New("durable backup parent must be an existing canonical directory")
	}
	info, err := os.Lstat(parent)
	if err != nil {
		return "", err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 || info.Mode().Perm()&0077 != 0 {
		return "", errors.New("durable backup parent must be a private real directory")
	}
	if err := os.Mkdir(destination, 0700); err != nil {
		return "", fmt.Errorf("reserve durable backup destination: %w", err)
	}
	if err := populatePatchBackup(manifest, installDir, destination, true); err != nil {
		_ = os.RemoveAll(destination)
		return "", err
	}
	if err := syncDirectoryPath(parent); err != nil {
		return "", err
	}
	return destination, nil
}

func populatePatchBackup(manifest PatchManifest, installDir, backupDir string, extended bool) error {
	if err := ValidatePatchManifest(manifest); err != nil {
		return fmt.Errorf("validate backup manifest: %w", err)
	}
	if installDir == "" {
		return fmt.Errorf("installation directory is required")
	}
	installed, err := os.OpenRoot(installDir)
	if err != nil {
		return fmt.Errorf("open installation: %w", err)
	}
	defer installed.Close()

	plan, err := planPathTransitions(installed, manifest.Files, false)
	if err != nil {
		return err
	}
	directories := make([]BackupIntegrityDirectory, 0, len(plan.dirs))
	for _, name := range plan.dirs {
		info, err := installed.Lstat(name)
		if err != nil {
			return err
		}
		if !info.IsDir() {
			return fmt.Errorf("transition directory changed: %q", name)
		}
		directories = append(directories, BackupIntegrityDirectory{Path: filepath.ToSlash(name), Mode: uint32(info.Mode().Perm()), Owner: readOwnership(info)})
	}
	modes := make(map[string]uint32)
	owners := make(map[string]*fileOwnership)
	for _, file := range manifest.Files {
		switch file.Status {
		case "A":
			//=============== Newly added files do not exist in the old version ======================
			//================= Recovery uses the manifest to remove them ======================

		case "M", "D":
			var mode uint32
			var owner *fileOwnership
			if err := copyBackupFileWithOwnership(
				installed,
				backupDir,
				file.Path,
				&mode, &owner,
			); err != nil {
				return fmt.Errorf(
					"back up %q: %w",
					file.Path,
					err,
				)
			}
			modes[file.Path] = mode
			owners[file.Path] = owner

		default:
			return fmt.Errorf(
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
		return fmt.Errorf("save backup manifest: %w", err)
	}
	var created []string
	if extended {
		created, err = findCreatedDirectories(installed, manifest.Files)
		if err != nil {
			return err
		}
	}
	var indexErr error
	if extended {
		indexErr = makeBackupIntegrityIndexWithOwners(backupDir, manifest, modes, owners, directories, created)
	} else {
		indexErr = makeBackupIntegrityIndexWithOwners(backupDir, manifest, modes, owners, directories)
	}
	if indexErr != nil {
		return fmt.Errorf("write backup integrity index: %w", indexErr)
	}
	if err := VerifyBackupIntegrity(backupDir); err != nil {
		return fmt.Errorf("verify new backup integrity: %w", err)
	}
	return syncDirectoryPath(backupDir)
}

func syncDirectoryPath(path string) error {
	if runtime.GOOS != "linux" {
		return nil
	}
	directory, err := os.Open(path)
	if err != nil {
		return err
	}
	return errors.Join(directory.Sync(), directory.Close())
}

func findCreatedDirectories(root *os.Root, files []PatchFile) ([]string, error) {
	created := map[string]bool{}
	for _, file := range files {
		if file.Status == "D" {
			continue
		}
		parts := strings.Split(file.Path, "/")
		missing := false
		for i := 1; i < len(parts); i++ {
			parent := strings.Join(parts[:i], "/")
			if missing {
				created[parent] = true
				continue
			}
			info, err := root.Lstat(filepath.FromSlash(parent))
			if err == nil {
				if info.IsDir() {
					continue
				}
				if !info.Mode().IsRegular() {
					return nil, fmt.Errorf("unsupported target parent %q", parent)
				}
				missing = true
				created[parent] = true
				continue
			}
			if !os.IsNotExist(err) && !errors.Is(err, syscall.ENOTDIR) {
				return nil, fmt.Errorf("inspect target parent %q: %w", parent, err)
			}
			// ENOTDIR means an approved source file is becoming a target
			// directory; the transition planner validated that relationship.
			missing = true
			created[parent] = true
		}
	}
	result := make([]string, 0, len(created))
	for name := range created {
		result = append(result, name)
	}
	sort.Slice(result, func(i, j int) bool {
		if len(result[i]) == len(result[j]) {
			return result[i] < result[j]
		}
		return len(result[i]) > len(result[j])
	})
	return result, nil
}

// =============== copyBackupFile copies one existing regular file ===================
// ================ from the installation to the backup directory =====================
func copyBackupFile(
	installed *os.Root,
	backupDir string,
	patchPath string,
	modeOut ...*uint32,
) error {
	var mode *uint32
	if len(modeOut) > 0 {
		mode = modeOut[0]
	}
	return copyBackupFileWithOwnership(installed, backupDir, patchPath, mode, nil)
}

func copyBackupFileWithOwnership(installed *os.Root, backupDir, patchPath string, modeOut *uint32, ownerOut **fileOwnership) error {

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

	if !openedInfo.Mode().IsRegular() || !os.SameFile(info, openedInfo) || info.Size() != openedInfo.Size() {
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

	if modeOut != nil {
		*modeOut = uint32(openedInfo.Mode().Perm())
	}
	if ownerOut != nil {
		*ownerOut = readOwnership(openedInfo)
	}
	if openedInfo.Size() < 0 || openedInfo.Size() > maxBackupSnapshotBytes {
		_ = target.Close()
		return fmt.Errorf("backup file exceeds size limit")
	}
	_, copyErr := io.CopyN(target, source, openedInfo.Size())
	if copyErr == nil {
		var extra [1]byte
		if n, err := source.Read(extra[:]); n != 0 || err != io.EOF {
			copyErr = fmt.Errorf("backup file changed during copy")
		}
	}

	if copyErr == nil {
		after, err := source.Stat()
		if err != nil {
			copyErr = err
		} else if after.Size() != openedInfo.Size() || !after.ModTime().Equal(openedInfo.ModTime()) || after.Mode() != openedInfo.Mode() {
			copyErr = fmt.Errorf("source changed while creating backup")
		}
	}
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
