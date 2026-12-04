package servicebackup

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"
)

type SnapshotIdentity struct {
	OperationID   string    `json:"operation_id"`
	SourceVersion string    `json:"source_version"`
	Database      string    `json:"database"`
	CreatedAt     time.Time `json:"created_at"`
}

var snapshotID = regexp.MustCompile(`^[a-zA-Z0-9_-]{8,128}$`)

func validateSnapshotIdentity(id *SnapshotIdentity) error {
	if id == nil || !snapshotID.MatchString(id.OperationID) ||
		strings.TrimSpace(id.SourceVersion) == "" || len(id.SourceVersion) > 256 ||
		strings.ContainsAny(id.SourceVersion, "\x00\r\n") || id.Database == "" || id.CreatedAt.IsZero() {
		return errors.New("invalid operation-bound service snapshot identity")
	}
	return nil
}

// CreateDurable publishes a verified SQL/storage snapshot in an already
// provisioned, private persistent directory. Caller must hold the operation
// lock and fence every writer; this function cannot establish those facts.
// It does not silently treat the legacy /tmp backup as crash-durable.
func CreateDurable(ctx context.Context, r Request, parent, operationID, sourceVersion string) (string, error) {
	if runtime.GOOS != "linux" {
		return "", errors.New("durable service snapshots require Linux")
	}
	identity := &SnapshotIdentity{OperationID: operationID, SourceVersion: sourceVersion, Database: r.DatabaseDump.Database, CreatedAt: time.Now().UTC()}
	if err := validateSnapshotIdentity(identity); err != nil {
		return "", err
	}
	if !filepath.IsAbs(parent) {
		return "", errors.New("absolute durable backup directory required")
	}
	parent = filepath.Clean(parent)
	resolved, err := filepath.EvalSymlinks(parent)
	if err != nil || resolved != parent {
		return "", errors.New("durable backup directory must not traverse symlinks")
	}
	for _, volatile := range []string{"/tmp", "/var/tmp", "/run", "/dev/shm"} {
		if parent == volatile || strings.HasPrefix(parent, volatile+"/") {
			return "", errors.New("backup directory must not be volatile")
		}
	}
	if parent == "/" {
		return "", errors.New("dedicated backup directory required")
	}
	info, err := os.Lstat(parent)
	if err != nil {
		return "", err
	}
	if !info.IsDir() || info.Mode().Perm()&0077 != 0 {
		return "", errors.New("durable backup directory must be private")
	}
	if !allowedService(r.Service) {
		return "", errors.New("invalid backup component")
	}
	final := filepath.Join(parent, operationID+"-"+r.Service)
	if _, err := os.Lstat(final); !errors.Is(err, os.ErrNotExist) {
		return "", errors.New("operation snapshot destination already exists or is inaccessible")
	}
	dir, err := createSnapshot(ctx, r, parent, identity)
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(dir)
	// Sync all directory entries bottom-up before atomic publication.
	var dirs []string
	if err := filepath.WalkDir(dir, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			dirs = append(dirs, path)
		}
		return nil
	}); err != nil {
		return "", err
	}
	for i := len(dirs) - 1; i >= 0; i-- {
		if err := syncDirectory(dirs[i]); err != nil {
			return "", err
		}
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	// The operation lock and private directory are the exclusive publication
	// boundary. A completed destination is never deliberately overwritten.
	if _, err := os.Lstat(final); !errors.Is(err, os.ErrNotExist) {
		return "", errors.New("operation snapshot destination already exists")
	}
	if err := os.Rename(dir, final); err != nil {
		return "", err
	}
	if err := syncDirectory(parent); err != nil {
		// Preserve the possibly published snapshot for operator inspection.
		return "", fmt.Errorf("snapshot publication durability uncertain: %w", err)
	}
	return final, nil
}

func syncDirectory(path string) error {
	d, err := os.Open(path)
	if err != nil {
		return err
	}
	return errors.Join(d.Sync(), d.Close())
}

func writeCompletionMarker(root *os.Root, digest [sha256.Size]byte) error {
	f, err := root.OpenFile("complete.sha256", os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, err = f.WriteString(hex.EncodeToString(digest[:]) + "\n")
	if err == nil {
		err = f.Sync()
	}
	return errors.Join(err, f.Close())
}

func verifyCompletionMarker(root *os.Root, manifest []byte) error {
	f, info, err := regularFile(root, "complete.sha256")
	if err != nil {
		return err
	}
	defer f.Close()
	if info.Size() != 65 {
		return errors.New("invalid snapshot completion marker")
	}
	data, err := io.ReadAll(io.LimitReader(f, 66))
	if err != nil {
		return err
	}
	digest := sha256.Sum256(manifest)
	if string(data) != hex.EncodeToString(digest[:])+"\n" {
		return errors.New("snapshot completion marker mismatch")
	}
	return nil
}

// VerifyOperationSnapshot rejects legacy or mismatched snapshots before
// recovery. Expected identity comes from the trusted operation journal.
func VerifyOperationSnapshot(dir, operationID, service, sourceVersion, database string) (Manifest, error) {
	m, err := Verify(dir)
	if err != nil {
		return Manifest{}, err
	}
	if m.Identity == nil || m.Identity.OperationID != operationID || m.Service != service ||
		m.Identity.SourceVersion != sourceVersion || m.Identity.Database != database {
		return Manifest{}, errors.New("snapshot does not belong to approved operation and database")
	}
	return m, nil
}
