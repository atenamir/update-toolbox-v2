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
	"strings"
	"time"

	"github.com/atenamir/update-toolbox-v2/internal/runtimeconfig"
)

// writeVerifiedDump owns the shared file lifecycle for native and Docker dumps.
// Provider-specific command arguments and credential policy belong to adapters.
func writeVerifiedDump(ctx context.Context, prefix string, cmd *exec.Cmd, secret string, label string, database string) (Result, error) {
	var zero Result
	if ctx == nil || cmd == nil {
		return zero, errors.New("dump context and command are required")
	}
	if err := ctx.Err(); err != nil {
		return zero, err
	}
	directory, err := os.MkdirTemp("/tmp", prefix)
	if err != nil {
		return zero, fmt.Errorf("create SQL backup directory: %w", err)
	}
	complete := false
	defer func() {
		if !complete {
			_ = os.RemoveAll(directory)
		}
	}()

	path := filepath.Join(directory, "database.sql")
	output, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return zero, fmt.Errorf("create SQL output: %w", err)
	}
	hash := sha256.New()
	cmd.Stdout = &boundedDumpWriter{writer: io.MultiWriter(output, hash), remaining: maxSQLDumpBytes, directory: directory}
	var stderr limitedStderr
	cmd.Stderr = &stderr
	cmd.WaitDelay = 5 * time.Second
	runErr := cmd.Run()
	syncErr := output.Sync()
	closeErr := output.Close()
	if runErr != nil {
		message := strings.TrimSpace(stderr.String())
		if secret != "" {
			message = strings.ReplaceAll(message, secret, "[REDACTED]")
		}
		if len(message) > 300 {
			message = message[:300]
		}
		if message == "" {
			return zero, fmt.Errorf("%s failed: %w", label, runErr)
		}
		return zero, fmt.Errorf("%s failed: %w (%s)", label, runErr, message)
	}
	if err := ctx.Err(); err != nil {
		return zero, err
	}
	if syncErr != nil {
		return zero, fmt.Errorf("sync SQL backup: %w", syncErr)
	}
	if closeErr != nil {
		return zero, fmt.Errorf("close SQL backup: %w", closeErr)
	}
	st, err := os.Stat(path)
	if err != nil {
		return zero, err
	}
	if st.Size() == 0 {
		return zero, errors.New("database dump was empty")
	}
	digest := hex.EncodeToString(hash.Sum(nil))
	meta := dumpMetadata{FormatVersion: 1, SHA256: digest, Size: st.Size(), Database: database}
	data, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		return zero, err
	}
	index, err := os.OpenFile(filepath.Join(directory, "integrity.json"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return zero, err
	}
	_, writeErr := index.Write(append(data, '\n'))
	if writeErr == nil {
		writeErr = index.Sync()
	}
	closeIndexErr := index.Close()
	if writeErr != nil {
		return zero, writeErr
	}
	if closeIndexErr != nil {
		return zero, closeIndexErr
	}
	if err := Verify(directory); err != nil {
		return zero, fmt.Errorf("verify database dump: %w", err)
	}
	complete = true
	return Result{Directory: directory, SQLPath: path, SHA256: digest, Size: st.Size(), Database: database}, nil
}

type boundedDumpWriter struct {
	writer       io.Writer
	remaining    int64
	directory    string
	checkedBytes int64
}

func (w *boundedDumpWriter) Write(p []byte) (int, error) {
	if int64(len(p)) > w.remaining {
		return 0, errors.New("SQL dump exceeds size limit")
	}
	if w.directory != "" && int64(len(p)) > w.checkedBytes {
		budget := max(int64(len(p)), min(w.remaining, int64(4<<20)))
		if err := runtimeconfig.CheckCopySpace(w.directory, uint64(budget)); err != nil {
			return 0, err
		}
		w.checkedBytes = budget
	}
	n, err := w.writer.Write(p)
	w.remaining -= int64(n)
	w.checkedBytes -= int64(n)
	return n, err
}
