package patch

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

// These caps protect snapshot creation from unexpectedly large or malformed
// backup trees. They are lab defaults, not a production retention policy.
const (
	maxBackupSnapshotFiles       = 100000
	maxBackupSnapshotBytes int64 = 32 << 30
)

// snapshotBackup makes a private, bounded copy of the input backup before
// verifying it. Recovery must use *only this copy*, never original backup
// paths after verification. A concurrent change to the original may make
// the copy fail verification; it cannot change the completed private copy.
func snapshotBackup(backupDir string) (string, error) {
	if backupDir == "" || !filepath.IsAbs(backupDir) {
		return "", errors.New("backup directory must be absolute")
	}
	info, err := os.Lstat(backupDir)
	if err != nil {
		return "", err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return "", errors.New("backup directory must be a real directory")
	}
	if err := checkBackupOwnership(info); err != nil {
		return "", err
	}
	source, err := os.OpenRoot(backupDir)
	if err != nil {
		return "", err
	}
	defer source.Close()

	directory, err := os.MkdirTemp("", "toolbox-recovery-snapshot-*")
	if err != nil {
		return "", err
	}
	complete := false
	defer func() {
		if !complete {
			_ = os.RemoveAll(directory)
		}
	}()
	destination, err := os.OpenRoot(directory)
	if err != nil {
		return "", err
	}
	defer destination.Close()

	var fileCount int
	var totalBytes int64
	err = filepath.WalkDir(backupDir, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		relative, err := filepath.Rel(backupDir, path)
		if err != nil {
			return err
		}
		if relative == "." {
			return nil
		}
		if !filepath.IsLocal(relative) {
			return fmt.Errorf("unsafe backup entry %q", relative)
		}
		info, err := source.Lstat(relative)
		if err != nil {
			return fmt.Errorf("inspect backup entry %q: %w", relative, err)
		}
		if entry.Type()&os.ModeSymlink != 0 || info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("symlink not allowed in backup snapshot: %q", relative)
		}
		if info.IsDir() {
			if err := destination.MkdirAll(relative, 0700); err != nil {
				return err
			}
			return nil
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("unsupported backup entry %q", relative)
		}
		fileCount++
		if fileCount > maxBackupSnapshotFiles || info.Size() < 0 || info.Size() > maxBackupSnapshotBytes-totalBytes {
			return errors.New("backup snapshot limits exceeded")
		}
		totalBytes += info.Size()

		input, err := source.Open(relative)
		if err != nil {
			return err
		}
		opened, err := input.Stat()
		if err != nil {
			_ = input.Close()
			return err
		}
		if !opened.Mode().IsRegular() || !os.SameFile(info, opened) || opened.Size() != info.Size() {
			_ = input.Close()
			return fmt.Errorf("backup entry changed during snapshot: %q", relative)
		}
		output, err := destination.OpenFile(relative, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			_ = input.Close()
			return err
		}
		n, copyErr := io.CopyN(output, input, opened.Size())
		var extra [1]byte
		extraCount, extraErr := input.Read(extra[:])
		after, statErr := input.Stat()
		inCloseErr := input.Close()
		syncErr := output.Sync()
		outCloseErr := output.Close()
		if copyErr != nil {
			return fmt.Errorf("snapshot %q: %w", relative, copyErr)
		}
		if n != opened.Size() || extraCount != 0 || extraErr != io.EOF {
			return fmt.Errorf("backup entry changed while copying: %q", relative)
		}
		if statErr != nil {
			return statErr
		}
		if after.Size() != opened.Size() || !after.ModTime().Equal(opened.ModTime()) || after.Mode() != opened.Mode() {
			return fmt.Errorf("backup entry changed while copying: %q", relative)
		}
		if inCloseErr != nil {
			return inCloseErr
		}
		if syncErr != nil {
			return syncErr
		}
		return outCloseErr
	})
	if err != nil {
		return "", err
	}
	if _, err := readVerifiedBackupManifest(directory); err != nil {
		return "", fmt.Errorf("verify private recovery snapshot: %w", err)
	}
	complete = true
	return directory, nil
}
