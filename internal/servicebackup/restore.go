package servicebackup

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/atenamir/update-toolbox-v2/internal/runtimeconfig"
)

// RestoreStorageToCopy restores storage/app files only into a new private lab
// directory; it never touches the original installation or imports SQL.
// It re-hashes each copied file against the verified manifest to fail closed
// if source content changes between verification and copying.
// The caller owns cleanup of the returned directory.
func RestoreStorageToCopy(ctx context.Context, backupDir string) (string, error) {
	if ctx == nil {
		return "", fmt.Errorf("context required")
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	manifest, err := Verify(backupDir)
	if err != nil {
		return "", fmt.Errorf("verify service backup before restore: %w", err)
	}
	src, err := os.OpenRoot(backupDir)
	if err != nil {
		return "", err
	}
	defer src.Close()
	destDir, err := os.MkdirTemp("", "toolbox-service-restore-*")
	if err != nil {
		return "", err
	}
	var bytes uint64
	for _, entry := range manifest.Files {
		if entry.Path == "database.sql" {
			continue
		}
		if entry.Size < 0 || uint64(entry.Size) > ^uint64(0)-bytes {
			_ = os.RemoveAll(destDir)
			return "", fmt.Errorf("invalid restore size")
		}
		bytes += uint64(entry.Size)
	}
	if err := runtimeconfig.CheckCopySpace(destDir, bytes); err != nil {
		_ = os.RemoveAll(destDir)
		return "", err
	}
	complete := false
	defer func() {
		if !complete {
			_ = os.RemoveAll(destDir)
		}
	}()
	dest, err := os.OpenRoot(destDir)
	if err != nil {
		return "", err
	}
	defer dest.Close()
	if err := dest.MkdirAll(filepath.Join("storage", "app"), 0700); err != nil {
		return "", err
	}
	for _, entry := range manifest.Files {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		if entry.Path == "database.sql" {
			continue
		}
		relative, err := filepath.Localize(entry.Path)
		if err != nil {
			return "", err
		}
		copied, err := copyHashed(ctx, src, dest, relative, relative, entry.Size)
		if err != nil {
			return "", fmt.Errorf("restore storage file %q: %w", entry.Path, err)
		}
		if copied.SHA256 != entry.SHA256 || copied.Size != entry.Size {
			return "", fmt.Errorf("file changed while restoring %q", entry.Path)
		}
		if entry.Metadata != nil {
			if err := restoreMetadata(dest, relative, *entry.Metadata); err != nil {
				return "", err
			}
		}
	}
	if err := restoreDirectoryMetadata(dest, manifest.StorageDirectories); err != nil {
		return "", err
	}
	complete = true
	return filepath.Join(destDir, "storage", "app"), nil
}
