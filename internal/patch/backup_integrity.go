package patch

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// BackupIntegrityIndex checks the patch-level backup at rest.
// Hashes detect accidental corruption; they do not authenticate an attacker
// able to rewrite both the backup and its index. Service/DB backups come later.
type BackupIntegrityIndex struct {
	FormatVersion  int                        `json:"format_version"`
	ManifestSHA256 string                     `json:"manifest_sha256"`
	Files          []BackupIntegrityFile      `json:"files"`
	Directories    []BackupIntegrityDirectory `json:"directories,omitempty"`
	CreatedDirs    []string                   `json:"created_directories,omitempty"`
}
type BackupIntegrityDirectory struct {
	Path  string         `json:"path"`
	Mode  uint32         `json:"mode"`
	Owner *fileOwnership `json:"owner,omitempty"`
}

type BackupIntegrityFile struct {
	Path   string         `json:"path"`
	SHA256 string         `json:"sha256"`
	Size   int64          `json:"size"`
	Mode   *uint32        `json:"mode,omitempty"`
	Owner  *fileOwnership `json:"owner,omitempty"`
}

func backupFileDigest(root *os.Root, name string) (string, int64, error) {
	info, err := root.Lstat(name)
	if err != nil {
		return "", 0, err
	}
	if !info.Mode().IsRegular() {
		return "", 0, fmt.Errorf("%q must be a regular file", name)
	}
	f, err := root.Open(name)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil {
		return "", 0, err
	}
	if !opened.Mode().IsRegular() || !os.SameFile(info, opened) || opened.Size() != info.Size() {
		return "", 0, fmt.Errorf("%q is not a regular opened file", name)
	}
	h := sha256.New()
	if opened.Size() < 0 || opened.Size() > maxBackupSnapshotBytes {
		return "", 0, fmt.Errorf("backup file exceeds size limit")
	}
	size, err := io.CopyN(h, f, opened.Size())
	if err != nil {
		return "", 0, err
	}
	var extra [1]byte
	if n, err := f.Read(extra[:]); n != 0 || err != io.EOF {
		return "", 0, fmt.Errorf("backup file changed during hashing")
	}
	return hex.EncodeToString(h.Sum(nil)), size, nil
}

func makeBackupIntegrityIndex(dir string, manifest PatchManifest, originalModes ...map[string]uint32) error {
	var modes map[string]uint32
	if len(originalModes) > 0 {
		modes = originalModes[0]
	}
	return makeBackupIntegrityIndexWithOwners(dir, manifest, modes, nil, nil)
}

func makeBackupIntegrityIndexWithOwners(dir string, manifest PatchManifest, modes map[string]uint32, owners map[string]*fileOwnership, directories []BackupIntegrityDirectory, created ...[]string) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	digest, _, err := backupFileDigest(root, "manifest.json")
	if err != nil {
		return fmt.Errorf("hash backup manifest: %w", err)
	}
	index := BackupIntegrityIndex{FormatVersion: 1, ManifestSHA256: digest, Files: make([]BackupIntegrityFile, 0), Directories: directories}
	if len(created) > 0 {
		index.FormatVersion = 2
		index.CreatedDirs = created[0]
	}
	for _, item := range manifest.Files {
		if item.Status != "M" && item.Status != "D" {
			continue
		}
		relative, err := filepath.Localize(item.Path)
		if err != nil {
			return err
		}
		hash, size, err := backupFileDigest(root, filepath.Join("files", relative))
		if err != nil {
			return fmt.Errorf("hash backup %q: %w", item.Path, err)
		}
		if manifest.FormatVersion == 2 && hash != item.SourceSHA256 {
			return fmt.Errorf("backup source hash mismatch for %q", item.Path)
		}
		entry := BackupIntegrityFile{Path: item.Path, SHA256: hash, Size: size}
		if modes != nil {
			mode, ok := modes[item.Path]
			if !ok {
				return fmt.Errorf("missing original mode for %q", item.Path)
			}
			entry.Mode = &mode
		}
		entry.Owner = owners[item.Path]
		index.Files = append(index.Files, entry)
	}
	data, err := json.MarshalIndent(index, "", "  ")
	if err != nil {
		return err
	}
	f, err := root.OpenFile("integrity.json", os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, writeErr := f.Write(append(data, '\n'))
	if writeErr == nil {
		writeErr = f.Sync()
	}
	closeErr := f.Close()
	if writeErr != nil {
		return writeErr
	}
	return closeErr
}

// VerifyBackupIntegrity rejects missing or corrupted patch-level backup data.
// Hashes detect corruption, not tampering by an attacker who can rewrite the index.
func VerifyBackupIntegrity(dir string) error {
	_, err := readVerifiedBackupManifest(dir)
	return err
}

const maxBackupIndexSize int64 = 16 << 20

// readBackupRegularFile reads at most limit bytes from one non-symlink file.
func readBackupRegularFile(root *os.Root, name string, limit int64) ([]byte, error) {
	info, err := root.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%q must be a regular file", name)
	}
	if info.Size() > limit {
		return nil, fmt.Errorf("%q exceeds size limit", name)
	}
	file, err := root.Open(name)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if !opened.Mode().IsRegular() || !os.SameFile(info, opened) || info.Size() != opened.Size() {
		return nil, fmt.Errorf("%q changed during open", name)
	}
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit || int64(len(data)) != opened.Size() {
		return nil, fmt.Errorf("%q exceeds size limit", name)
	}
	return data, nil
}

// readVerifiedBackupManifest parses the exact manifest bytes whose digest is
// checked, and returns those values to recovery without a second path read.
// This does not make concurrently mutable backup files immutable; callers must
// operate on exclusive, trusted snapshots before production use.
func readVerifiedBackupManifest(dir string, originalModes ...map[string]uint32) (PatchManifest, error) {
	return readVerifiedBackupEntries(dir, nil, originalModes...)
}

func readVerifiedBackupEntries(dir string, entries map[string]BackupIntegrityFile, originalModes ...map[string]uint32) (PatchManifest, error) {
	return readVerifiedBackupMetadata(dir, entries, nil, originalModes...)
}

func readVerifiedBackupMetadata(dir string, entries map[string]BackupIntegrityFile, directories *[]BackupIntegrityDirectory, originalModes ...map[string]uint32) (PatchManifest, error) {
	return readVerifiedBackupMetadataExtended(dir, entries, directories, nil, originalModes...)
}

func readVerifiedBackupMetadataExtended(dir string, entries map[string]BackupIntegrityFile, directories *[]BackupIntegrityDirectory, createdDirs *[]string, originalModes ...map[string]uint32) (PatchManifest, error) {
	var empty PatchManifest
	if dir == "" || !filepath.IsAbs(dir) {
		return empty, fmt.Errorf("backup directory must be absolute")
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return empty, fmt.Errorf("inspect backup directory: %w", err)
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return empty, fmt.Errorf("backup directory must be a real directory")
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return empty, err
	}
	defer root.Close()
	indexData, err := readBackupRegularFile(root, "integrity.json", maxBackupIndexSize)
	if err != nil {
		return empty, fmt.Errorf("read backup index: %w", err)
	}
	var index BackupIntegrityIndex
	if err := json.Unmarshal(indexData, &index); err != nil {
		return empty, fmt.Errorf("decode backup index: %w", err)
	}
	if index.FormatVersion != 1 && index.FormatVersion != 2 {
		return empty, fmt.Errorf("unsupported backup integrity format %d", index.FormatVersion)
	}
	if index.FormatVersion == 1 && len(index.CreatedDirs) != 0 {
		return empty, fmt.Errorf("legacy backup contains created directory metadata")
	}
	manifestData, err := readBackupRegularFile(root, "manifest.json", maxManifestSize)
	if err != nil {
		return empty, fmt.Errorf("read backup manifest: %w", err)
	}
	digest := sha256.Sum256(manifestData)
	if index.ManifestSHA256 != hex.EncodeToString(digest[:]) {
		return empty, fmt.Errorf("backup manifest integrity mismatch")
	}
	var manifest PatchManifest
	if err := json.Unmarshal(manifestData, &manifest); err != nil {
		return empty, fmt.Errorf("decode backup manifest: %w", err)
	}
	if err := ValidatePatchManifest(manifest); err != nil {
		return empty, fmt.Errorf("validate backup manifest: %w", err)
	}
	expected := make(map[string]PatchFile, len(manifest.Files))
	for _, file := range manifest.Files {
		if file.Status == "M" || file.Status == "D" {
			expected[file.Path] = file
		}
	}
	if len(index.Files) != len(expected) {
		return empty, fmt.Errorf("backup index file count mismatch")
	}
	seen := make(map[string]bool, len(index.Files))
	for _, entry := range index.Files {
		source, exists := expected[entry.Path]
		if !exists || seen[entry.Path] {
			return empty, fmt.Errorf("unexpected or repeated backup index path %q", entry.Path)
		}
		seen[entry.Path] = true
		if len(entry.SHA256) != 64 || entry.SHA256 != strings.ToLower(entry.SHA256) {
			return empty, fmt.Errorf("invalid backup SHA256 for %q", entry.Path)
		}
		if decoded, err := hex.DecodeString(entry.SHA256); err != nil || len(decoded) != sha256.Size {
			return empty, fmt.Errorf("invalid backup SHA256 for %q", entry.Path)
		}
		if entry.Mode != nil && *entry.Mode > 0777 {
			return empty, fmt.Errorf("invalid original file mode for %q", entry.Path)
		}
		if err := entry.Owner.validate(); err != nil {
			return empty, err
		}
		if entry.Size < 0 {
			return empty, fmt.Errorf("invalid backup size for %q", entry.Path)
		}
		rel, err := filepath.Localize(entry.Path)
		if err != nil {
			return empty, err
		}
		actual, size, err := backupFileDigest(root, filepath.Join("files", rel))
		if err != nil {
			return empty, fmt.Errorf("inspect backup %q: %w", entry.Path, err)
		}
		if actual != entry.SHA256 || size != entry.Size {
			return empty, fmt.Errorf("backup integrity mismatch for %q", entry.Path)
		}
		if manifest.FormatVersion == 2 && entry.SHA256 != source.SourceSHA256 {
			return empty, fmt.Errorf("backup source hash mismatch for %q", entry.Path)
		}
		if entries != nil {
			entries[entry.Path] = entry
		}
		if len(originalModes) > 0 && entry.Mode != nil {
			originalModes[0][entry.Path] = *entry.Mode
		}
	}
	if err := validateTransitionDirectoryMetadata(manifest, index.Directories); err != nil {
		return empty, err
	}
	if directories != nil {
		*directories = index.Directories
	}
	if err := validateCreatedDirectoryMetadata(manifest, index.CreatedDirs); err != nil {
		return empty, err
	}
	if createdDirs != nil {
		*createdDirs = append((*createdDirs)[:0], index.CreatedDirs...)
	}
	return manifest, nil
}

func validateCreatedDirectoryMetadata(manifest PatchManifest, directories []string) error {
	if len(directories) > maxBackupSnapshotFiles {
		return fmt.Errorf("too many created directories")
	}
	allowed := map[string]bool{}
	for _, file := range manifest.Files {
		if file.Status == "D" {
			continue
		}
		for parent := filepath.ToSlash(filepath.Dir(filepath.FromSlash(file.Path))); parent != "."; parent = filepath.ToSlash(filepath.Dir(filepath.FromSlash(parent))) {
			allowed[parent] = true
		}
	}
	seen := map[string]bool{}
	for _, directory := range directories {
		if !validPatchPath(directory) || !allowed[directory] || seen[directory] {
			return fmt.Errorf("invalid created directory metadata: %q", directory)
		}
		seen[directory] = true
	}
	return nil
}

func validateTransitionDirectoryMetadata(manifest PatchManifest, directories []BackupIntegrityDirectory) error {
	if len(directories) > maxBackupSnapshotFiles {
		return fmt.Errorf("too many backup directories")
	}
	added, expected := map[string]bool{}, map[string]bool{}
	for _, file := range manifest.Files {
		if file.Status == "A" {
			added[file.Path] = true
		}
	}
	for _, file := range manifest.Files {
		if file.Status != "D" {
			continue
		}
		var parents []string
		for parent := filepath.ToSlash(filepath.Dir(filepath.FromSlash(file.Path))); parent != "."; parent = filepath.ToSlash(filepath.Dir(filepath.FromSlash(parent))) {
			parents = append(parents, parent)
			if added[parent] {
				for _, p := range parents {
					expected[p] = true
				}
				break
			}
		}
	}
	if len(directories) != len(expected) {
		return fmt.Errorf("transition directory metadata count mismatch")
	}
	seen := map[string]bool{}
	for _, dir := range directories {
		if !validPatchPath(dir.Path) || dir.Mode > 0777 || seen[dir.Path] || !expected[dir.Path] {
			return fmt.Errorf("invalid transition directory metadata: %q", dir.Path)
		}
		if err := dir.Owner.validate(); err != nil {
			return err
		}
		seen[dir.Path] = true
	}
	return nil
}
