package dbbackup

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/atenamir/update-toolbox-v2/internal/runtimeconfig"
	"github.com/atenamir/update-toolbox-v2/internal/workflow"
)

// ImportVerifiedDump implements V1's Docker MariaDB import primitive with
// a verified, isolated SQL input. The caller must fence all writers, authorize
// the exact target and arrange schema reconciliation and post-import health.
// It deliberately does not drop a database or claim full coordinated rollback.
func ImportVerifiedDump(ctx context.Context, r Request, backup Result) error {
	if ctx == nil {
		return errors.New("context required")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if backup.Database != r.Database {
		return errors.New("SQL snapshot does not match approved database identity")
	}
	if err := VerifyResult(backup); err != nil {
		return err
	}
	return ImportApprovedSQL(ctx, r, backup)
}

// ImportApprovedSQL accepts a digest from an already verified operation snapshot.
// The caller must enforce trusted operation identity and write isolation.
func ImportApprovedSQL(ctx context.Context, r Request, backup Result) error {
	if ctx == nil {
		return errors.New("context required")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := r.validate(); err != nil {
		return err
	}
	if backup.Database != r.Database || backup.Database == "" ||
		backup.Size <= 0 || backup.Size > maxSQLDumpBytes ||
		filepath.Clean(backup.SQLPath) != filepath.Join(backup.Directory, "database.sql") {
		return errors.New("SQL snapshot does not match approved database identity")
	}
	// Copy and verify before executing *any* SQL. Feeding an unchecked
	// stream to MariaDB and checking its hash afterwards is too late.
	dir, err := os.MkdirTemp("", "toolbox-sql-import-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	if err := runtimeconfig.CheckCopySpace(dir, uint64(backup.Size)); err != nil {
		return err
	}
	root, err := os.OpenRoot(backup.Directory)
	if err != nil {
		return err
	}
	defer root.Close()
	info, err := root.Lstat("database.sql")
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() != backup.Size {
		return errors.New("SQL snapshot changed before import")
	}
	source, err := root.Open("database.sql")
	if err != nil {
		return err
	}
	defer source.Close()
	opened, err := source.Stat()
	if err != nil {
		return err
	}
	if !os.SameFile(info, opened) || !opened.Mode().IsRegular() || opened.Size() != backup.Size {
		return errors.New("SQL snapshot changed during open")
	}
	input, err := os.OpenFile(filepath.Join(dir, "database.sql"), os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer input.Close()
	h := sha256.New()
	reader := cancelReader{ctx: ctx, reader: source}
	if _, err := io.CopyN(io.MultiWriter(input, h), reader, backup.Size); err != nil {
		return err
	}
	var extra [1]byte
	if n, err := reader.Read(extra[:]); n != 0 || err != io.EOF || hex.EncodeToString(h.Sum(nil)) != backup.SHA256 {
		return errors.New("SQL snapshot bytes do not match approved digest")
	}
	if _, err := input.Seek(0, io.SeekStart); err != nil {
		return err
	}
	docker, err := runtimeconfig.ExecutableFromEnv("TOOLBOX_DOCKER_BIN", "docker")
	if err != nil {
		return err
	}
	client, err := runtimeconfig.ExecutableFromEnv("TOOLBOX_CONTAINER_MARIADB_BIN", "mariadb")
	if err != nil {
		return err
	}
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return err
	}
	name := "toolbox-sql-import-" + hex.EncodeToString(nonce[:])
	label := "io.update-toolbox.import=" + name
	args := []string{"compose", "-f", r.ComposeFile, "run", "--rm", "--no-deps", "--name", name, "--label", label, "-T", "-e", "MYSQL_PWD",
		r.DatabaseService, client, "--binary-mode", "--user=" + r.Username, "--host=" + r.Host, "--port=" + r.Port, "--database=" + r.Database}
	cmd := exec.CommandContext(ctx, docker, args...)
	workflow.ConfigureLocalProcess(cmd)
	cmd.WaitDelay = 5 * time.Second
	cmd.Env = append(os.Environ(), "MYSQL_PWD="+r.Password)
	cmd.Stdin = input
	cmd.Stdout = io.Discard
	// Do not return SQL client output: it may contain customer data or secrets.
	cmd.Stderr = io.Discard
	if err := cmd.Run(); err != nil || ctx.Err() != nil {
		// Kill only the uniquely labelled container created for this invocation.
		// A Docker daemon request may still be in flight, so even successful
		// cleanup is not proof of database consistency or remote writer safety.
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
		defer cancel()
		cleanupErr := cleanupImportContainer(cleanup, docker, label)
		return fmt.Errorf("MariaDB import failed (%s); verify remote termination and database consistency: %w", name, errors.Join(err, ctx.Err(), cleanupErr, workflow.ErrExternalExecutionUncertain))
	}
	return nil
}

type cancelReader struct {
	ctx    context.Context
	reader io.Reader
}

func (r cancelReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.reader.Read(p)
}
