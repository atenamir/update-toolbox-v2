package patch

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// ============== CreatePatchArchiveSafe builds, verifies and publishes =======================
// =================== a patch archive without overwriting an existing file ======================
func CreatePatchArchiveSafe(
	manifest PatchManifest,
	repoPath string,
	outputPath string,
) error {

	//================== Validate patch metadata before creating files ======================
	if err := ValidatePatchManifest(manifest); err != nil {
		return fmt.Errorf("validate patch manifest: %w", err)
	}

	if strings.TrimSpace(outputPath) == "" {
		return fmt.Errorf("output path is required")
	}

	if strings.TrimSpace(repoPath) == "" {
		return fmt.Errorf("repository path is required")
	}

	outputPath = filepath.Clean(outputPath)
	outputDir := filepath.Dir(outputPath)

	//=============== The destination directory must already exist =====================
	info, err := os.Stat(outputDir)
	if err != nil {
		return fmt.Errorf("access output directory: %w", err)
	}

	if !info.IsDir() {
		return fmt.Errorf(
			"output parent %q is not a directory",
			outputDir,
		)
	}

	//============= Create temporary file in the destination filesystem ====================
	tempFile, err := os.CreateTemp(outputDir, ".patch-*.tmp")
	if err != nil {
		return fmt.Errorf("create temporary patch: %w", err)
	}

	tempPath := tempFile.Name()

	//================ Remove temporary name on success or failure =================
	defer os.Remove(tempPath)

	if err := tempFile.Close(); err != nil {
		return fmt.Errorf("close temporary patch: %w", err)
	}

	//=============== Generate the archive =================
	if err := CreatePatchArchive(
		manifest,
		repoPath,
		tempPath,
	); err != nil {
		return fmt.Errorf("build patch archive: %w", err)
	}

	//==================== Verify archive structure and file hashes =======================
	if err := VerifyPatchArchive(tempPath); err != nil {
		return fmt.Errorf("verify generated patch: %w", err)
	}

	//=============== Flush completed archive contents to storage ======================
	completedFile, err := os.OpenFile(
		tempPath,
		os.O_RDWR,
		0,
	)
	if err != nil {
		return fmt.Errorf("open completed patch: %w", err)
	}

	if err := completedFile.Sync(); err != nil {
		completedFile.Close()
		return fmt.Errorf("sync patch archive: %w", err)
	}

	if err := completedFile.Close(); err != nil {
		return fmt.Errorf("close completed patch: %w", err)
	}

	//=============== Publish the verified file without overwriting ===============
	//============== an existing destination =================
	if err := os.Link(tempPath, outputPath); err != nil {
		return fmt.Errorf(
			"publish patch archive to %q: %w",
			outputPath,
			err,
		)
	}

	return nil
}
