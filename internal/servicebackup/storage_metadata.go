package servicebackup

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Metadata originates only from the operator-owned source snapshot. It is
// not read from the patch archive. Backups remain private regardless of
// the original permissions; metadata is applied only to a restore copy.
type storageMetadata struct {
	Mode uint32  `json:"mode"`
	UID  *uint32 `json:"uid,omitempty"`
	GID  *uint32 `json:"gid,omitempty"`
}
type storageDirectory struct {
	Path     string          `json:"path"`
	Metadata storageMetadata `json:"metadata"`
}

func captureMetadata(info os.FileInfo) *storageMetadata {
	uid, gid := storageOwner(info)
	return &storageMetadata{Mode: uint32(info.Mode().Perm()), UID: uid, GID: gid}
}

func requirePrivateSnapshot(info os.FileInfo) error {
	if !info.IsDir() || info.Mode().Perm()&0077 != 0 {
		return errors.New("operation snapshot directory must be private")
	}
	uid, _ := storageOwner(info)
	if uid == nil || *uid != uint32(os.Geteuid()) {
		return errors.New("operation snapshot directory must belong to the operator")
	}
	return nil
}

func (m storageMetadata) validate() error {
	if m.Mode > 0777 || (m.UID == nil) != (m.GID == nil) {
		return errors.New("invalid storage metadata")
	}
	if m.UID != nil && (*m.UID == ^uint32(0) || *m.GID == ^uint32(0)) {
		return errors.New("invalid storage owner")
	}
	return nil
}

func validateStorageMetadata(m Manifest) error {
	if len(m.StorageDirectories) > maxFiles {
		return errors.New("storage directory limit exceeded")
	}
	// Old snapshots without metadata remain readable in the laboratory.
	if len(m.StorageDirectories) == 0 {
		for _, entry := range m.Files {
			if entry.Metadata != nil {
				return errors.New("storage metadata lacks directory inventory")
			}
		}
		return nil
	}
	if m.Identity == nil {
		return errors.New("storage metadata requires operation-bound snapshot")
	}
	dirs := map[string]bool{}
	for _, dir := range m.StorageDirectories {
		local, err := filepath.Localize(dir.Path)
		if err != nil || filepath.ToSlash(local) != dir.Path || (dir.Path != "storage/app" && !strings.HasPrefix(dir.Path, "storage/app/")) || dirs[dir.Path] {
			return errors.New("invalid storage directory metadata path")
		}
		if dir.Path != "storage/app" && excluded(m.Service, strings.TrimPrefix(dir.Path, "storage/app/")) {
			return errors.New("excluded storage directory in snapshot metadata")
		}
		if err := dir.Metadata.validate(); err != nil {
			return err
		}
		dirs[dir.Path] = true
	}
	if !dirs["storage/app"] {
		return errors.New("missing storage root metadata")
	}
	for dir := range dirs {
		if dir != "storage/app" && !dirs[filepath.ToSlash(filepath.Dir(filepath.FromSlash(dir)))] {
			return errors.New("missing parent directory metadata")
		}
	}
	for _, entry := range m.Files {
		if entry.Path == "database.sql" {
			if entry.Metadata != nil {
				return errors.New("unexpected SQL ownership metadata")
			}
			continue
		}
		if entry.Metadata == nil || dirs[entry.Path] || !dirs[filepath.ToSlash(filepath.Dir(filepath.FromSlash(entry.Path)))] {
			return errors.New("missing or conflicting storage file metadata")
		}
		if err := entry.Metadata.validate(); err != nil {
			return err
		}
	}
	return nil
}

func restoreMetadata(root *os.Root, name string, m storageMetadata) error {
	if err := m.validate(); err != nil {
		return err
	}
	info, err := root.Lstat(name)
	if err != nil {
		return err
	}
	if !info.IsDir() && !info.Mode().IsRegular() {
		return errors.New("invalid storage restore entry")
	}
	f, err := root.Open(name)
	if err != nil {
		return err
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil {
		return err
	}
	if !os.SameFile(info, opened) {
		return errors.New("storage restore entry changed")
	}
	if m.UID != nil {
		uid, gid := storageOwner(opened)
		if uid == nil || gid == nil {
			return errors.New("storage ownership unsupported on this host")
		}
		if *uid != *m.UID || *gid != *m.GID {
			if err := f.Chown(int(*m.UID), int(*m.GID)); err != nil {
				return fmt.Errorf("restore storage ownership: %w", err)
			}
		}
	}
	return f.Chmod(os.FileMode(m.Mode))
}

func restoreDirectoryMetadata(root *os.Root, directories []storageDirectory) error {
	for _, dir := range directories {
		if err := root.MkdirAll(filepath.FromSlash(dir.Path), 0700); err != nil {
			return err
		}
	}
	// Finalize children before parents that might have restrictive modes.
	sort.Slice(directories, func(i, j int) bool { return len(directories[i].Path) > len(directories[j].Path) })
	for _, dir := range directories {
		if err := restoreMetadata(root, filepath.FromSlash(dir.Path), dir.Metadata); err != nil {
			return err
		}
	}
	return nil
}

func sameStorageOwner(a, b os.FileInfo) bool {
	u1, g1 := storageOwner(a)
	u2, g2 := storageOwner(b)
	if u1 == nil || u2 == nil || g1 == nil || g2 == nil {
		return u1 == nil && u2 == nil && g1 == nil && g2 == nil
	}
	return *u1 == *u2 && *g1 == *g2
}
