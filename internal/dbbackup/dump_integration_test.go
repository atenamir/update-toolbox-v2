package dbbackup

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// TestMariaDBDumpRestoreIntegration runs only with TOOLBOX_DB_INTEGRATION=1.
// It creates a unique disposable Compose project (no host ports, no bind
// mounts, no named volumes) and exercises the real Dump implementation.
// Never point this test at any existing application/Compose installation.
func TestMariaDBDumpRestoreIntegration(t *testing.T) {
	if os.Getenv("TOOLBOX_DB_INTEGRATION") != "1" {
		t.Skip("set TOOLBOX_DB_INTEGRATION=1 for disposable MariaDB integration")
	}
	if runtime.GOOS != "linux" {
		t.Skip("Linux Docker integration test")
	}
	if _, err := exec.LookPath("docker"); err != nil {
		t.Fatalf("docker CLI required: %v", err)
	}
	runCtx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	random := make([]byte, 8)
	if _, err := rand.Read(random); err != nil {
		t.Fatal(err)
	}
	project := "toolboxdbtest" + hex.EncodeToString(random)
	dir := t.TempDir()
	composePath := filepath.Join(dir, "compose.yaml")
	// These passwords are intentionally fixed and valid ONLY for this isolated lab.
	// No port is published and there are no persistent volumes.
	const dbPassword = "toolbox-only-lab-password-2026"
	const rootPassword = "toolbox-only-lab-root-2026"
	content := `name: ` + project + `
services:
  baadbaan_db:
    image: mariadb:11.4
    environment:
      MARIADB_ROOT_PASSWORD: ` + rootPassword + `
      MARIADB_DATABASE: lab_source
      MARIADB_USER: toolbox
      MARIADB_PASSWORD: ` + dbPassword + `
    healthcheck:
      test: ["CMD", "healthcheck.sh", "--connect", "--innodb_initialized"]
      interval: 2s
      timeout: 3s
      retries: 45
`
	if err := os.WriteFile(composePath, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	// Never assume a pre-existing Compose project: use an unpredictable unique name.
	compose := func(ctx context.Context, args ...string) (string, error) {
		all := append([]string{"compose", "-p", project, "-f", composePath}, args...)
		cmd := exec.CommandContext(ctx, "docker", all...)
		output, err := cmd.CombinedOutput()
		return string(output), err
	}
	t.Cleanup(func() {
		cleanCtx, cleanCancel := context.WithTimeout(context.Background(), 45*time.Second)
		defer cleanCancel()
		_, _ = compose(cleanCtx, "down", "--volumes", "--remove-orphans")
	})
	if out, err := compose(runCtx, "up", "-d", "--wait", "--wait-timeout", "120"); err != nil {
		t.Fatalf("start disposable MariaDB: %v: %s", err, out)
	}

	sqlExec := func(query, db string, root bool) (string, error) {
		args := []string{"compose", "-p", project, "-f", composePath, "exec", "-T", "-e", "MYSQL_PWD", "baadbaan_db", "mariadb"}
		if root {
			args = append(args, "--user=root")
		} else {
			args = append(args, "--user=toolbox")
		}
		if db != "" {
			args = append(args, "--database="+db)
		}
		args = append(args, "--batch", "--skip-column-names", "--execute="+query)
		cmd := exec.CommandContext(runCtx, "docker", args...)
		pw := dbPassword
		if root {
			pw = rootPassword
		}
		cmd.Env = append(os.Environ(), "MYSQL_PWD="+pw)
		data, err := cmd.CombinedOutput()
		return strings.TrimSpace(string(data)), err
	}
	seed := `CREATE TABLE lab_records (id INT PRIMARY KEY, label VARCHAR(50)); INSERT INTO lab_records (id,label) VALUES (1,'alpha'),(2,'beta');`
	if out, err := sqlExec(seed, "lab_source", false); err != nil {
		t.Fatalf("seed lab DB: %v %s", err, out)
	}
	if out, err := sqlExec("CREATE DATABASE lab_restore", "", true); err != nil {
		t.Fatalf("create restore DB: %v %s", err, out)
	}
	request := Request{ComposeFile: composePath, DatabaseService: "baadbaan_db", Host: "baadbaan_db", Port: "3306", Database: "lab_source", Username: "toolbox", Password: dbPassword}
	dump, err := Dump(runCtx, request)
	if err != nil {
		t.Fatalf("real MariaDB Dump failed: %v", err)
	}
	defer os.RemoveAll(dump.Directory)
	if err := Verify(dump.Directory); err != nil {
		t.Fatalf("verify SQL dump integrity: %v", err)
	}

	// Feed dump content through stdin into a distinct empty lab database. The
	// destination is inside the same disposable MariaDB instance, not a customer DB.
	f, err := os.Open(dump.SQLPath)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	restoreArgs := []string{"compose", "-p", project, "-f", composePath, "exec", "-T", "-e", "MYSQL_PWD", "baadbaan_db", "mariadb", "--user=root", "--database=lab_restore"}
	restoreCmd := exec.CommandContext(runCtx, "docker", restoreArgs...)
	restoreCmd.Env = append(os.Environ(), "MYSQL_PWD="+rootPassword)
	restoreCmd.Stdin = f
	restoreOutput, err := restoreCmd.CombinedOutput()
	if err != nil {
		t.Fatalf("restore SQL dump: %v: %s", err, restoreOutput)
	}
	original, err := sqlExec("SELECT GROUP_CONCAT(CONCAT(id,':',label) ORDER BY id SEPARATOR ',') FROM lab_records", "lab_source", false)
	if err != nil {
		t.Fatal(fmt.Errorf("query source: %w", err))
	}
	restored, err := sqlExec("SELECT GROUP_CONCAT(CONCAT(id,':',label) ORDER BY id SEPARATOR ',') FROM lab_records", "lab_restore", true)
	if err != nil {
		t.Fatal(fmt.Errorf("query restored data: %w", err))
	}
	if original != "1:alpha,2:beta" || restored != original {
		t.Fatalf("round-trip mismatch: source=%q restored=%q", original, restored)
	}
	if out, err := sqlExec("ALTER TABLE lab_records ADD COLUMN migrated INT; DELETE FROM lab_records WHERE id=2;", "lab_source", false); err != nil {
		t.Fatalf("simulate partial migration: %v %s", err, out)
	}
	if err := ImportVerifiedDump(runCtx, request, dump); err != nil {
		t.Fatalf("Go verified import: %v", err)
	}
	restored, err = sqlExec("SELECT GROUP_CONCAT(CONCAT(id,':',label) ORDER BY id SEPARATOR ',') FROM lab_records", "lab_source", false)
	if err != nil || restored != original {
		t.Fatalf("verified import failed to restore rows: %q %v", restored, err)
	}
	columns, err := sqlExec("SELECT COUNT(*) FROM information_schema.columns WHERE table_schema=DATABASE() AND table_name='lab_records' AND column_name='migrated'", "lab_source", false)
	if err != nil || columns != "0" {
		t.Fatalf("verified import failed to restore schema: %q %v", columns, err)
	}
	t.Logf("PASS real MariaDB Go Dump -> verified Go import -> schema and row recovery: %s (%d bytes)", project, dump.Size)
}
