// Package servicebackup builds a disposable, verified SQL + storage/app snapshot.
// No command in this package performs a customer restore or modifies the source.
package servicebackup

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/atenamir/update-toolbox-v2/internal/dbbackup"
	"github.com/atenamir/update-toolbox-v2/internal/runtimeconfig"
)

const (
	maxFiles          = 100000
	maxBytes    int64 = 32 << 30
	maxManifest int64 = 16 << 20
)

type Entry struct {
	Path     string           `json:"path"`
	SHA256   string           `json:"sha256"`
	Size     int64            `json:"size"`
	Metadata *storageMetadata `json:"metadata,omitempty"`
}

type Manifest struct {
	FormatVersion      int                 `json:"format_version"`
	Service            string              `json:"service"`
	Files              []Entry             `json:"files"`
	Identity           *SnapshotIdentity   `json:"identity,omitempty"`
	DatabaseInventory  *dbbackup.Inventory `json:"database_inventory,omitempty"`
	StorageDirectories []storageDirectory  `json:"storage_directories,omitempty"`
}

type Request struct {
	Service           string
	StorageApp        string          // absolute, approved lab storage/app path
	DatabaseDump      dbbackup.Result // completed and verified by dbbackup
	DatabaseInventory *dbbackup.Inventory
}

func allowedService(s string) bool { return s == "baadbaan" || s == "technical" }

func excluded(service, relative string) bool {
	if service != "baadbaan" {
		return false
	}
	for _, piece := range strings.Split(filepath.ToSlash(relative), "/") {
		switch piece {
		case "patches", "versions", "backup":
			return true
		}
	}
	base := filepath.Base(relative)
	return base == "support.txt" || base == "exp.txt"
}

func regularFile(root *os.Root, relative string) (*os.File, os.FileInfo, error) {
	st, err := root.Lstat(relative)
	if err != nil {
		return nil, nil, err
	}
	if !st.Mode().IsRegular() {
		return nil, nil, fmt.Errorf("non-regular source file %q", relative)
	}
	f, err := root.Open(relative)
	if err != nil {
		return nil, nil, err
	}
	opened, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, nil, err
	}
	if !opened.Mode().IsRegular() || !os.SameFile(st, opened) || opened.Size() != st.Size() {
		_ = f.Close()
		return nil, nil, fmt.Errorf("changed or unsafe file %q", relative)
	}
	return f, opened, nil
}

func copyHashed(ctx context.Context, from *os.Root, to *os.Root, source, target string, limit int64) (Entry, error) {
	var zero Entry
	input, st, err := regularFile(from, source)
	if err != nil {
		return zero, err
	}
	defer input.Close()
	if st.Size() < 0 || st.Size() > limit {
		return zero, errors.New("source exceeds snapshot byte budget")
	}
	if err := to.MkdirAll(filepath.Dir(target), 0700); err != nil {
		return zero, err
	}
	output, err := to.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return zero, err
	}
	h := sha256.New()
	reader := contextReader{ctx: ctx, reader: input}
	size, copyErr := io.CopyN(io.MultiWriter(output, h), reader, st.Size())
	var extra [1]byte
	n, extraErr := reader.Read(extra[:])
	after, statErr := input.Stat()
	syncErr := output.Sync()
	closeErr := output.Close()
	if copyErr != nil {
		return zero, copyErr
	}
	if statErr != nil {
		return zero, statErr
	}
	if n != 0 || extraErr != io.EOF || after.Size() != st.Size() || !after.ModTime().Equal(st.ModTime()) || after.Mode() != st.Mode() || !sameStorageOwner(st, after) {
		return zero, fmt.Errorf("source changed while copying %q", source)
	}
	if syncErr != nil {
		return zero, syncErr
	}
	if closeErr != nil {
		return zero, closeErr
	}
	return Entry{Path: filepath.ToSlash(target), SHA256: hex.EncodeToString(h.Sum(nil)), Size: size, Metadata: captureMetadata(st)}, nil
}

// Create builds a private, completed backup and returns its absolute directory.
// The caller owns cleanup. SQL dump is obtained separately with a DB adapter.
// Caller must quiesce application writes for a *consistent* service snapshot.
func Create(ctx context.Context, r Request) (string, error) {
	return createSnapshot(ctx, r, "", nil)
}

func createSnapshot(ctx context.Context, r Request, parent string, identity *SnapshotIdentity) (string, error) {
	if ctx == nil {
		return "", errors.New("context required")
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if !allowedService(r.Service) {
		return "", errors.New("service must be baadbaan or technical")
	}
	if r.StorageApp == "" || !filepath.IsAbs(r.StorageApp) {
		return "", errors.New("storage/app absolute path required")
	}
	st, err := os.Lstat(r.StorageApp)
	if err != nil {
		return "", err
	}
	if !st.IsDir() || st.Mode()&os.ModeSymlink != 0 {
		return "", errors.New("storage/app must be real directory")
	}
	var verifyErr error
	if identity != nil {
		verifyErr = dbbackup.VerifyResult(r.DatabaseDump)
	} else {
		verifyErr = dbbackup.Verify(r.DatabaseDump.Directory)
	}
	if verifyErr != nil {
		return "", fmt.Errorf("verify database input: %w", verifyErr)
	}
	sqlPath := filepath.Join(r.DatabaseDump.Directory, "database.sql")
	if filepath.Clean(sqlPath) != filepath.Clean(r.DatabaseDump.SQLPath) {
		return "", errors.New("SQL path does not match verified DB artifact")
	}
	if r.DatabaseDump.Size <= 0 || len(r.DatabaseDump.SHA256) != 64 {
		return "", errors.New("invalid database dump result")
	}
	src, err := os.OpenRoot(r.StorageApp)
	if err != nil {
		return "", err
	}
	defer src.Close()
	dump, err := os.OpenRoot(r.DatabaseDump.Directory)
	if err != nil {
		return "", err
	}
	defer dump.Close()
	dir, err := os.MkdirTemp(parent, "toolbox-servicebackup-*")
	if err != nil {
		return "", err
	}
	complete := false
	defer func() {
		if !complete {
			_ = os.RemoveAll(dir)
		}
	}()
	dest, err := os.OpenRoot(dir)
	if err != nil {
		return "", err
	}
	defer dest.Close()
	entries := make([]Entry, 0)
	if err := runtimeconfig.CheckCopySpace(dir, uint64(r.DatabaseDump.Size)); err != nil {
		return "", err
	}
	sql, err := copyHashed(ctx, dump, dest, "database.sql", "database.sql", maxBytes)
	if err != nil {
		return "", fmt.Errorf("snapshot database dump: %w", err)
	}
	if sql.SHA256 != r.DatabaseDump.SHA256 || sql.Size != r.DatabaseDump.Size {
		return "", errors.New("database dump changed during service snapshot")
	}
	sql.Metadata = nil // SQL artifacts are always private, never deployment files.
	entries = append(entries, sql)
	directories := []storageDirectory{}
	count := 1
	total := sql.Size
	if total > maxBytes {
		return "", errors.New("SQL backup exceeds snapshot limit")
	}
	err = filepath.WalkDir(r.StorageApp, func(p string, e os.DirEntry, walkErr error) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(r.StorageApp, p)
		if err != nil {
			return err
		}
		if rel == "." {
			if identity != nil {
				if st.Mode()&(os.ModeSetuid|os.ModeSetgid|os.ModeSticky) != 0 {
					return errors.New("special storage root permissions unsupported")
				}
				directories = append(directories, storageDirectory{Path: "storage/app", Metadata: *captureMetadata(st)})
			}
			return nil
		}
		if !filepath.IsLocal(rel) {
			return fmt.Errorf("unsafe storage path %q", rel)
		}
		if excluded(r.Service, rel) {
			if e.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		info, err := src.Lstat(rel)
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("symlink not supported: %q", rel)
		}
		if identity != nil && info.Mode()&(os.ModeSetuid|os.ModeSetgid|os.ModeSticky) != 0 {
			return fmt.Errorf("special storage permissions unsupported: %q", rel)
		}
		if info.IsDir() {
			if identity != nil {
				if len(directories) >= maxFiles {
					return errors.New("too many storage directories")
				}
				directories = append(directories, storageDirectory{Path: filepath.ToSlash(filepath.Join("storage", "app", rel)), Metadata: *captureMetadata(info)})
			}
			return nil
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("unsupported file type: %q", rel)
		}
		count++
		if count > maxFiles || info.Size() < 0 || info.Size() > maxBytes-total {
			return errors.New("service backup limits exceeded")
		}
		if err := runtimeconfig.CheckCopySpace(dir, uint64(info.Size())); err != nil {
			return err
		}
		target := filepath.Join("storage", "app", rel)
		entry, err := copyHashed(ctx, src, dest, rel, target, maxBytes-total)
		if err != nil {
			return err
		}
		if entry.Size != info.Size() {
			return errors.New("storage size changed before snapshot")
		}
		if identity == nil {
			entry.Metadata = nil
		}
		total += entry.Size
		entries = append(entries, entry)
		return nil
	})
	if err != nil {
		return "", err
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Path < entries[j].Path })
	manifest := Manifest{FormatVersion: 1, Service: r.Service, Files: entries, Identity: identity, DatabaseInventory: r.DatabaseInventory, StorageDirectories: directories}
	if identity != nil {
		manifest.FormatVersion = 2
	}
	data, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return "", err
	}
	if len(data) > int(maxManifest) {
		return "", errors.New("service manifest exceeds limit")
	}
	f, err := dest.OpenFile("manifest.json", os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return "", err
	}
	_, writeErr := f.Write(append(data, '\n'))
	if writeErr == nil {
		writeErr = f.Sync()
	}
	closeErr := f.Close()
	if writeErr != nil {
		return "", writeErr
	}
	if closeErr != nil {
		return "", closeErr
	}
	if identity != nil {
		digest := sha256.Sum256(append(data, '\n'))
		if err := writeCompletionMarker(dest, digest); err != nil {
			return "", err
		}
	}
	if _, err := Verify(dir); err != nil {
		return "", fmt.Errorf("verify service backup: %w", err)
	}
	complete = true
	return dir, nil
}

// Verify checks all declared file sizes/digests and rejects undeclared entries.
// This detects accidental corruption but does not authenticate provenance.
func Verify(dir string) (Manifest, error) {
	var zero Manifest
	if dir == "" || !filepath.IsAbs(dir) {
		return zero, errors.New("backup directory must be absolute")
	}
	st, err := os.Lstat(dir)
	if err != nil {
		return zero, err
	}
	if !st.IsDir() || st.Mode()&os.ModeSymlink != 0 {
		return zero, errors.New("invalid service backup directory")
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return zero, err
	}
	defer root.Close()
	f, info, err := regularFile(root, "manifest.json")
	if err != nil {
		return zero, err
	}
	if info.Size() > maxManifest {
		_ = f.Close()
		return zero, errors.New("oversized service manifest")
	}
	data, err := io.ReadAll(io.LimitReader(f, maxManifest+1))
	closeErr := f.Close()
	if err != nil {
		return zero, err
	}
	if closeErr != nil {
		return zero, closeErr
	}
	if int64(len(data)) > maxManifest || int64(len(data)) != info.Size() {
		return zero, errors.New("oversized service manifest")
	}
	var manifest Manifest
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&manifest); err != nil {
		return zero, err
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		return zero, errors.New("service manifest contains trailing data")
	}
	if manifest.FormatVersion == 2 {
		if err := requirePrivateSnapshot(st); err != nil {
			return zero, err
		}
		if err := validateSnapshotIdentity(manifest.Identity); err != nil {
			return zero, err
		}
		if err := verifyCompletionMarker(root, data); err != nil {
			return zero, err
		}
	} else if manifest.FormatVersion != 1 || manifest.Identity != nil {
		return zero, errors.New("unsupported service snapshot format")
	}
	if manifest.DatabaseInventory != nil {
		if manifest.Identity == nil {
			return zero, errors.New("database inventory requires operation-bound snapshot")
		}
		if err := manifest.DatabaseInventory.Validate(); err != nil {
			return zero, err
		}
	}
	if !allowedService(manifest.Service) || len(manifest.Files) == 0 || len(manifest.Files) > maxFiles {
		return zero, errors.New("invalid service manifest")
	}
	if err := validateStorageMetadata(manifest); err != nil {
		return zero, err
	}
	expected := make(map[string]bool, len(manifest.Files))
	var total int64
	for _, entry := range manifest.Files {
		local, err := filepath.Localize(entry.Path)
		if err != nil {
			return zero, err
		}
		if entry.Path != "database.sql" && !strings.HasPrefix(entry.Path, "storage/app/") {
			return zero, fmt.Errorf("unexpected service backup path %q", entry.Path)
		}
		if entry.Path != "database.sql" && excluded(manifest.Service, strings.TrimPrefix(entry.Path, "storage/app/")) {
			return zero, errors.New("excluded storage entry in snapshot")
		}
		if expected[entry.Path] || entry.Size < 0 || entry.Size > maxBytes-total {
			return zero, errors.New("duplicate path or invalid backup size")
		}
		expected[entry.Path] = true
		total += entry.Size
		decoded, err := hex.DecodeString(entry.SHA256)
		if err != nil || len(decoded) != sha256.Size || entry.SHA256 != strings.ToLower(entry.SHA256) {
			return zero, errors.New("invalid digest")
		}
		src, st, err := regularFile(root, local)
		if err != nil {
			return zero, err
		}
		if st.Size() != entry.Size {
			_ = src.Close()
			return zero, fmt.Errorf("service backup integrity mismatch (size): %q", entry.Path)
		}
		h := sha256.New()
		n, copyErr := io.Copy(h, io.LimitReader(src, entry.Size+1))
		closeErr := src.Close()
		if copyErr != nil {
			return zero, copyErr
		}
		if closeErr != nil {
			return zero, closeErr
		}
		if n != entry.Size || hex.EncodeToString(h.Sum(nil)) != entry.SHA256 {
			return zero, fmt.Errorf("service backup integrity mismatch: %q", entry.Path)
		}
	}
	if !expected["database.sql"] {
		return zero, errors.New("database.sql is required")
	}
	seen := map[string]bool{}
	err = filepath.WalkDir(dir, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		if rel == "." {
			return nil
		}
		if !filepath.IsLocal(rel) {
			return errors.New("unsafe backup entry")
		}
		info, err := root.Lstat(rel)
		if err != nil {
			return err
		}
		if info.IsDir() {
			return nil
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("unsafe backup file %q", rel)
		}
		name := filepath.ToSlash(rel)
		if name == "manifest.json" || (manifest.FormatVersion == 2 && name == "complete.sha256") {
			return nil
		}
		if !expected[name] {
			return fmt.Errorf("undeclared backup file %q", name)
		}
		seen[name] = true
		return nil
	})
	if err != nil {
		return zero, err
	}
	if len(seen) != len(expected) {
		return zero, errors.New("missing declared backup content")
	}
	return manifest, nil
}

type contextReader struct {
	ctx    context.Context
	reader io.Reader
}

func (r contextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.reader.Read(p)
}
