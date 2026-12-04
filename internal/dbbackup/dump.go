// Package dbbackup provides a guarded MariaDB dump primitive for disposable
// integration labs. It does not expose a customer-facing backup command yet.
package dbbackup

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"

	"github.com/atenamir/update-toolbox-v2/internal/runtimeconfig"
)

var namePattern = regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9_-]*$`)
var databasePattern = regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9_$-]*$`)

// Request is supplied by the approved service inventory, not by an update archive.
// Password must never be logged or sent in CLI arguments.
type Request struct {
	ComposeFile     string
	DatabaseService string
	Host            string
	Port            string
	Database        string
	Username        string
	Password        string
}

// Result is meaningful only after an exit-code-zero, nonempty dump and durable
// integrity metadata have been written.
type Result struct {
	Directory string `json:"directory"`
	SQLPath   string `json:"sql_path"`
	SHA256    string `json:"sha256"`
	Size      int64  `json:"size"`
	Database  string `json:"database,omitempty"`
}

type dumpMetadata struct {
	FormatVersion int    `json:"format_version"`
	SHA256        string `json:"sha256"`
	Size          int64  `json:"size"`
	Database      string `json:"database,omitempty"`
}

func (r Request) validate() error {
	if runtime.GOOS != "linux" {
		return errors.New("MariaDB backup lab currently requires Linux")
	}
	if r.ComposeFile == "" || !filepath.IsAbs(r.ComposeFile) {
		return errors.New("compose file must be an absolute path")
	}
	st, err := os.Lstat(r.ComposeFile)
	if err != nil {
		return fmt.Errorf("inspect compose file: %w", err)
	}
	if !st.Mode().IsRegular() {
		return errors.New("compose file must be a regular file")
	}
	if !namePattern.MatchString(r.DatabaseService) {
		return errors.New("invalid database service name")
	}
	if r.Host == "" || strings.ContainsAny(r.Host, " \t\r\n\x00") || strings.HasPrefix(r.Host, "-") {
		return errors.New("invalid database host")
	}
	port, err := strconv.Atoi(r.Port)
	if err != nil || port < 1 || port > 65535 || strconv.Itoa(port) != r.Port {
		return errors.New("database port must be a canonical number from 1 to 65535")
	}
	if !databasePattern.MatchString(r.Database) {
		return errors.New("invalid database name")
	}
	if !databasePattern.MatchString(r.Username) {
		return errors.New("invalid database username")
	}
	if r.Password == "" || strings.ContainsRune(r.Password, 0) {
		return errors.New("database password is missing or invalid")
	}
	return nil
}

// Dump runs Docker Compose with a MariaDB client inside an ephemeral container.
// The client sees MYSQL_PWD through inherited environment, never command args.
// Warning: MYSQL_PWD still exists in the process/container environment and is
// visible to sufficiently privileged local/Docker users.
func Dump(ctx context.Context, r Request) (Result, error) {
	var zero Result
	if ctx == nil {
		return zero, errors.New("context is required")
	}
	if err := ctx.Err(); err != nil {
		return zero, err
	}
	if err := r.validate(); err != nil {
		return zero, err
	}
	docker, err := runtimeconfig.ExecutableFromEnv("TOOLBOX_DOCKER_BIN", "docker")
	if err != nil {
		return zero, err
	}
	dump, err := runtimeconfig.ExecutableFromEnv("TOOLBOX_CONTAINER_MARIADB_DUMP_BIN", "mariadb-dump")
	if err != nil {
		return zero, err
	}
	args := []string{
		"compose", "-f", r.ComposeFile, "run", "--rm", "--no-deps", "-T", "-e", "MYSQL_PWD",
		r.DatabaseService, dump,
		"--single-transaction", "--quick", "--routines", "--events", "--triggers", "--add-drop-table",
		"--user=" + r.Username, "--host=" + r.Host, "--port=" + r.Port,
		"--", r.Database,
	}
	cmd := exec.CommandContext(ctx, docker, args...)
	cmd.Env = append(os.Environ(), "MYSQL_PWD="+r.Password)
	return writeVerifiedDump(ctx, "toolbox-dbbackup-*", cmd, r.Password, "database dump command", r.Database)
}

// limitedStderr prevents external commands from exhausting memory.
type limitedStderr struct{ data []byte }

func (b *limitedStderr) Write(p []byte) (int, error) {
	const limit = 4096
	remaining := limit - len(b.data)
	if remaining > 0 {
		if len(p) < remaining {
			remaining = len(p)
		}
		b.data = append(b.data, p[:remaining]...)
	}
	return len(p), nil
}
func (b *limitedStderr) String() string { return string(b.data) }

// Verify detects corruption of a completed dump at rest; it is not proof of
// SQL restorability or authenticity against an attacker able to rewrite both files.
func Verify(dir string) error {
	return verifyDump(dir, nil)
}

// VerifyResult checks the exact identity returned by a trusted dump operation.
func VerifyResult(expected Result) error {
	if expected.Database == "" || filepath.Clean(expected.SQLPath) != filepath.Join(expected.Directory, "database.sql") {
		return errors.New("invalid database backup identity")
	}
	return verifyDump(expected.Directory, &expected)
}

const maxSQLDumpBytes int64 = 32 << 30

func verifyDump(dir string, expected *Result) error {
	if dir == "" || !filepath.IsAbs(dir) {
		return errors.New("dump directory must be absolute")
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return errors.New("dump directory must be a real directory")
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	indexInfo, err := root.Lstat("integrity.json")
	if err != nil {
		return err
	}
	const maxSQLIndexBytes int64 = 4096
	if !indexInfo.Mode().IsRegular() || indexInfo.Size() > maxSQLIndexBytes {
		return errors.New("invalid or oversized SQL integrity index")
	}
	index, err := root.Open("integrity.json")
	if err != nil {
		return err
	}
	openedIndex, err := index.Stat()
	if err != nil {
		_ = index.Close()
		return err
	}
	if !openedIndex.Mode().IsRegular() || !os.SameFile(indexInfo, openedIndex) {
		_ = index.Close()
		return errors.New("SQL integrity index changed during open")
	}
	data, readErr := io.ReadAll(io.LimitReader(index, maxSQLIndexBytes+1))
	closeErr := index.Close()
	if readErr != nil {
		return readErr
	}
	if closeErr != nil {
		return closeErr
	}
	if int64(len(data)) > maxSQLIndexBytes {
		return errors.New("SQL integrity index exceeds size limit")
	}
	var meta dumpMetadata
	if err := json.Unmarshal(data, &meta); err != nil {
		return err
	}
	if meta.FormatVersion != 1 || meta.Size <= 0 || meta.Size > maxSQLDumpBytes || len(meta.SHA256) != 64 {
		return errors.New("invalid SQL dump integrity metadata")
	}
	if expected != nil && (meta.Database != expected.Database || meta.SHA256 != expected.SHA256 || meta.Size != expected.Size) {
		return errors.New("SQL backup identity differs from approved snapshot")
	}
	info, err = root.Lstat("database.sql")
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return errors.New("SQL dump is not a regular file")
	}
	f, err := root.Open("database.sql")
	if err != nil {
		return err
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil {
		return err
	}
	if !opened.Mode().IsRegular() || !os.SameFile(info, opened) || opened.Size() != meta.Size {
		return errors.New("SQL dump integrity mismatch")
	}
	hash := sha256.New()
	n, err := io.CopyN(hash, f, meta.Size)
	if err != nil {
		return err
	}
	var extra [1]byte
	count, endErr := f.Read(extra[:])
	if count != 0 || endErr != io.EOF || n != meta.Size || hex.EncodeToString(hash.Sum(nil)) != meta.SHA256 {
		return errors.New("SQL dump integrity mismatch")
	}
	return nil
}
