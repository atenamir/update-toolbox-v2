package patch

import (
	"archive/tar"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/atenamir/update-toolbox-v2/internal/runtimeconfig"
)

// ================== ApplyPatchToCopy applies a verified patch to a separate ==================
// ================== lab installation without modifying the original =====================
func ApplyPatchToCopy(
	archivePath, installDir string,
) (updatedPath, backupPath string, err error) {
	return ApplyPatchToCopyWithPolicy(archivePath, installDir, nil)
}

func ApplyPatchToCopyWithPolicy(archivePath, installDir string, extra []string) (updatedPath, backupPath string, err error) {
	if strings.TrimSpace(archivePath) == "" {
		return "", "", fmt.Errorf("patch path is required")
	}
	if strings.TrimSpace(installDir) == "" {
		return "", "", fmt.Errorf("installation path is required")
	}

	workDir, err := os.MkdirTemp("", "toolbox-apply-*")
	if err != nil {
		return "", "", fmt.Errorf("create workspace: %w", err)
	}

	complete := false
	var createdBackup string
	defer func() {
		if !complete {
			_ = os.RemoveAll(workDir)
			if createdBackup != "" {
				_ = os.RemoveAll(createdBackup)
			}
		}
	}()

	//================ Keep a private snapshot of the patch ==================
	snapshotPath := filepath.Join(workDir, "patch.tar.gz")

	if err := copyPatchSnapshot(
		archivePath,
		snapshotPath,
	); err != nil {
		return "", "", err
	}

	//============== Verify the exact patch snapshot we will apply ======================
	manifest, err := ReadVerifiedPatchManifest(snapshotPath)
	if err != nil {
		return "", "", fmt.Errorf("verify patch: %w", err)
	}

	if err := ValidateProtectedManifest(manifest, extra); err != nil {
		return "", "", err
	}

	//============== Disallow symlinks in this lab installation ========================
	if manifest.Target != nil {
		if err := runtimeconfig.Compatible(*manifest.Target, runtimeconfig.DetectHost()); err != nil {
			return "", "", fmt.Errorf("incompatible patch target: %w", err)
		}
	}

	if err := checkInstallationFiles(installDir); err != nil {
		return "", "", err
	}

	updatedDir := filepath.Join(workDir, "installation")

	if err := copyInstallationSnapshot(installDir, updatedDir); err != nil {
		return "", "", fmt.Errorf("copy installation: %w", err)
	}

	installed, err := os.OpenRoot(updatedDir)
	if err != nil {
		return "", "", fmt.Errorf("open copied installation: %w", err)
	}
	defer installed.Close()

	//================= Check the source version before changing files =========================
	if err := CheckInstalledVersion(
		manifest,
		filepath.Join(updatedDir, "version.txt"),
	); err != nil {
		return "", "", err
	}

	//================== Ensure file operations can be applied ======================
	if err := checkApplyTargets(installed, manifest); err != nil {
		return "", "", err
	}

	//================== Back up old files before applying changes =====================
	backupDir, err := CreateBackup(manifest, updatedDir)
	if err != nil {
		return "", "", fmt.Errorf("create backup: %w", err)
	}
	createdBackup = backupDir
	backupPath = backupDir

	//================== Apply added, modified and deleted files ==================
	if err := applyArchiveFiles(
		installed,
		snapshotPath,
		manifest,
	); err != nil {
		return "", "", fmt.Errorf("apply patch files: %w", err)
	}

	if manifest.Composer != nil {
		if err := verifyComposerTree(installed, manifest.Composer.TargetTreeSHA256); err != nil {
			return "", "", err
		}
	}
	//================= Update version only after all file operations succeed ===================
	if err := installed.WriteFile(
		"version.txt",
		[]byte(manifest.ToVersion+"\n"),
		0644,
	); err != nil {
		return "", "", fmt.Errorf("update installed version: %w", err)
	}

	//=============== The original installation remains unchanged ==============
	_ = os.Remove(snapshotPath)

	complete = true
	return updatedDir, backupDir, nil
}

// ======== copyPatchSnapshot streams the patch to a private file ====================
// ============== Unlike os.ReadFile, it does not load the entire archive into RAM =======================
func copyPatchSnapshot(sourcePath, targetPath string) error {
	if err := copyBundleForInspection(sourcePath, targetPath); err != nil {
		return fmt.Errorf("copy patch snapshot: %w", err)
	}
	return nil
}

// ================= checkInstallationFiles rejects symlinks and special files =========================
// ============= in the lab installation before copying it ===================
func checkInstallationFiles(installDir string) error {
	return filepath.WalkDir(
		installDir,
		func(filePath string, entry os.DirEntry, err error) error {
			if err != nil {
				return err
			}

			info, err := os.Lstat(filePath)
			if err != nil {
				return err
			}

			if info.Mode()&os.ModeSymlink != 0 {
				return fmt.Errorf(
					"symlink not supported: %q",
					filePath,
				)
			}

			if !info.IsDir() && !info.Mode().IsRegular() {
				return fmt.Errorf(
					"unsupported installation entry: %q",
					filePath,
				)
			}

			return nil
		},
	)
}

// ============== checkApplyTargets verifies that file operations match ==================
// =============== the current installation before creating a backup ====================
func checkApplyTargets(
	installed *os.Root,
	manifest PatchManifest,
) error {

	if err := ValidatePatchManifest(manifest); err != nil {
		return err
	}

	if manifest.Composer != nil {
		if err := verifyComposerTree(installed, manifest.Composer.SourceTreeSHA256); err != nil {
			return err
		}
	}
	if _, err := planPathTransitions(installed, manifest.Files, false); err != nil {
		return err
	}
	for _, file := range manifest.Files {
		if file.Status == "A" {
			continue
		}
		relativePath, err := filepath.Localize(file.Path)
		if err != nil {
			return err
		}

		info, statErr := installed.Lstat(relativePath)

		switch file.Status {
		case "M", "D":
			if statErr != nil {
				return fmt.Errorf(
					"required file %q: %w",
					file.Path,
					statErr,
				)
			}
			if !info.Mode().IsRegular() {
				return fmt.Errorf(
					"expected regular file: %q",
					file.Path,
				)
			}
			if manifest.FormatVersion == 2 {
				if err := checkSourceIdentity(installed, relativePath, info, file); err != nil {
					return err
				}
			}

		default:
			return fmt.Errorf(
				"unsupported status %q",
				file.Status,
			)
		}
	}

	return nil
}

// =============== applyArchiveFiles extracts verified changes and removes ====================
// =============== files marked as deleted in the manifest ==================
func applyArchiveFiles(
	root *os.Root,
	archivePath string,
	manifest PatchManifest,
) error {

	stream, err := openBoundedArchive(archivePath, maxArchiveSize+maxTarOverheadBytes)
	if err != nil {
		return err
	}
	defer stream.Close()

	actions := make(map[string]PatchFile, len(manifest.Files))
	for _, file := range manifest.Files {
		actions[file.Path] = file
	}

	plan, err := planPathTransitions(root, manifest.Files, false)
	if err != nil {
		return err
	}
	if err := plan.remove(root); err != nil {
		return err
	}
	synced := map[string]bool{}
	for _, name := range append(append([]string{}, plan.files...), plan.dirs...) {
		parent := filepath.Dir(name)
		if !synced[parent] {
			if err := syncRootAncestors(root, parent); err != nil {
				return err
			}
			synced[parent] = true
		}
	}
	tr := stream.tar
	written := make(map[string]bool)

	for {
		header, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return fmt.Errorf("read archive: %w", err)
		}

		if header.Name == "manifest.json" {
			continue
		}

		if header.Typeflag != tar.TypeReg &&
			header.Typeflag != tar.TypeRegA {
			return fmt.Errorf(
				"unsupported entry %q",
				header.Name,
			)
		}

		if !strings.HasPrefix(header.Name, "files/") {
			return fmt.Errorf(
				"unexpected entry %q",
				header.Name,
			)
		}

		patchPath := strings.TrimPrefix(
			header.Name,
			"files/",
		)

		entry := actions[patchPath]
		status := entry.Status
		if status != "A" && status != "M" {
			return fmt.Errorf(
				"unexpected patch file %q",
				patchPath,
			)
		}

		if written[patchPath] {
			return fmt.Errorf(
				"duplicate patch file %q",
				patchPath,
			)
		}

		relativePath, err := filepath.Localize(patchPath)
		if err != nil {
			return err
		}

		if err := writeArchiveEntryAtomic(root, tr, header, entry, relativePath); err != nil {
			return fmt.Errorf("write %q: %w", patchPath, err)
		}

		written[patchPath] = true
	}

	if err := stream.finish(); err != nil {
		return err
	}
	for _, file := range manifest.Files {
		if file.Status != "D" && !written[file.Path] {
			return fmt.Errorf("missing patch content for %q", file.Path)
		}
	}

	return nil
}

func writeArchiveEntryAtomic(root *os.Root, tr io.Reader, header *tar.Header, entry PatchFile, relativePath string) error {
	parent := filepath.Dir(relativePath)
	if err := root.MkdirAll(parent, 0755); err != nil {
		return err
	}
	var owner *fileOwnership
	if entry.Status == "M" {
		info, err := root.Lstat(relativePath)
		if err != nil || !info.Mode().IsRegular() {
			return fmt.Errorf("modified destination changed before publish")
		}
		owner = readOwnership(info)
	}
	tempName, target, err := createRootTemp(root, parent)
	if err != nil {
		return err
	}
	removeTemp := true
	defer func() {
		if removeTemp {
			_ = root.Remove(tempName)
		}
	}()
	hasher := sha256.New()
	_, copyErr := io.CopyN(io.MultiWriter(target, hasher), tr, header.Size)
	if copyErr == nil && (hex.EncodeToString(hasher.Sum(nil)) != entry.SHA256 || header.Mode != int64(targetPatchMode(entry))) {
		copyErr = fmt.Errorf("applied bytes or mode differ from verified archive")
	}
	if copyErr == nil {
		copyErr = applyOwnership(target, owner)
	}
	if copyErr == nil {
		copyErr = target.Chmod(os.FileMode(header.Mode))
	}
	if copyErr == nil {
		copyErr = target.Sync()
	}
	if err := errors.Join(copyErr, target.Close()); err != nil {
		return err
	}
	if entry.Status == "A" {
		if err := root.Link(tempName, relativePath); err != nil {
			return err
		}
		if err := root.Remove(tempName); err != nil {
			return err
		}
	} else if err := root.Rename(tempName, relativePath); err != nil {
		return err
	}
	removeTemp = false
	return syncRootAncestors(root, parent)
}

// Git's mode tracks the owner executable bit; customer permission and
// ownership policy is independent of the Git tree's conventional 0644/0755.
func checkSourceIdentity(root *os.Root, path string, info os.FileInfo, file PatchFile) error {
	digest, err := hashRootFile(root, path)
	if err != nil {
		return fmt.Errorf("hash installed source %q: %w", file.Path, err)
	}
	if digest != file.SourceSHA256 {
		return fmt.Errorf("source file drift: %q", file.Path)
	}
	if runtime.GOOS != "windows" && uint32(info.Mode().Perm())&0100 != file.SourceMode&0100 {
		return fmt.Errorf("source executable mode drift: %q", file.Path)
	}
	return nil
}
