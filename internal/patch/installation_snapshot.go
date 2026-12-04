package patch

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
)

// copyInstallationSnapshot is the lab filesystem copy used by both apply and
// recovery. Unlike os.CopyFS, it retains the exact ordinary permission bits,
// including on unchanged private configuration files. The caller must own
// the private destination and quiesce the source for coherent snapshots.
// Linux ownership is retained; ACLs and other deployment metadata require a production adapter.
func copyInstallationSnapshot(sourceDir, destinationDir string) error {
	if err := checkInstallationFiles(sourceDir); err != nil {
		return err
	}
	source, err := os.OpenRoot(sourceDir)
	if err != nil {
		return err
	}
	defer source.Close()
	if err := os.Mkdir(destinationDir, 0700); err != nil {
		return err
	}
	dest, err := os.OpenRoot(destinationDir)
	if err != nil {
		return err
	}
	defer dest.Close()
	type directory struct {
		path  string
		mode  os.FileMode
		owner *fileOwnership
	}
	var dirs []directory
	var total int64
	var count int
	err = filepath.WalkDir(sourceDir, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(sourceDir, path)
		if err != nil {
			return err
		}
		if rel == "." {
			return nil
		}
		if !filepath.IsLocal(rel) {
			return fmt.Errorf("unsafe installation path %q", rel)
		}
		info, err := source.Lstat(rel)
		if err != nil {
			return err
		}
		count++
		if count > maxBackupSnapshotFiles {
			return fmt.Errorf("installation snapshot entry limit exceeded")
		}
		if info.IsDir() {
			if err := dest.Mkdir(rel, 0700); err != nil {
				return err
			}
			dirs = append(dirs, directory{rel, info.Mode().Perm(), readOwnership(info)})
			return nil
		}
		if !info.Mode().IsRegular() || info.Size() < 0 || info.Size() > maxBackupSnapshotBytes-total {
			return fmt.Errorf("invalid or oversized installation entry %q", rel)
		}
		total += info.Size()
		return copyInstallationFile(source, dest, rel, info)
	})
	if err != nil {
		return err
	}
	// Preserve directory modes after populating the private copy.
	for i := len(dirs) - 1; i >= 0; i-- {
		directory, err := dest.Open(dirs[i].path)
		if err != nil {
			return err
		}
		err = applyOwnership(directory, dirs[i].owner)
		if err == nil {
			err = directory.Chmod(dirs[i].mode)
		}
		closeErr := directory.Close()
		if err != nil {
			return err
		}
		if closeErr != nil {
			return closeErr
		}
	}
	return nil
}

func copyInstallationFile(source, dest *os.Root, rel string, info os.FileInfo) error {
	in, err := source.Open(rel)
	if err != nil {
		return err
	}
	defer in.Close()
	opened, err := in.Stat()
	if err != nil {
		return err
	}
	if !opened.Mode().IsRegular() || !os.SameFile(info, opened) || info.Size() != opened.Size() {
		return fmt.Errorf("installation entry changed during open: %q", rel)
	}
	out, err := dest.OpenFile(rel, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, copyErr := io.CopyN(out, in, opened.Size())
	if copyErr == nil {
		var extra [1]byte
		if n, err := in.Read(extra[:]); n != 0 || err != io.EOF {
			copyErr = fmt.Errorf("installation entry grew during copy: %q", rel)
		}
	}
	if copyErr == nil {
		after, err := in.Stat()
		if err != nil {
			copyErr = err
		} else if after.Size() != opened.Size() || !after.ModTime().Equal(opened.ModTime()) || after.Mode() != opened.Mode() {
			copyErr = fmt.Errorf("installation entry changed during copy: %q", rel)
		}
	}
	if copyErr == nil {
		copyErr = applyOwnership(out, readOwnership(opened))
	}
	if copyErr == nil {
		copyErr = out.Chmod(opened.Mode().Perm())
	}
	if copyErr == nil {
		copyErr = out.Sync()
	}
	closeErr := out.Close()
	if copyErr != nil {
		return copyErr
	}
	return closeErr
}
