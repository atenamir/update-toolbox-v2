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

// TestNativeMariaDBRestoreIntegration is opt-in and deliberately restricted
// to WSL, which is the intended disposable lab environment. It creates only
// uniquely named temporary databases and removes those exact names on exit.
// Run with sudo because the default Ubuntu MariaDB root account uses
// Unix-socket authentication.
func TestNativeMariaDBRestoreIntegration(t *testing.T) {
	if os.Getenv("TOOLBOX_NATIVE_DB_INTEGRATION") != "1" {
		t.Skip("set TOOLBOX_NATIVE_DB_INTEGRATION=1 to run native MariaDB restore lab")
	}
	if runtime.GOOS != "linux" {
		t.Skip("Linux-only MariaDB integration")
	}
	release, err := os.ReadFile("/proc/sys/kernel/osrelease")
	if err != nil || !strings.Contains(strings.ToLower(string(release)), "microsoft") {
		t.Fatal("native destructive database fixture restricted to Ubuntu WSL lab")
	}
	if os.Geteuid() != 0 {
		t.Fatal("run the isolated native MariaDB integration test with sudo")
	}
	for _, name := range []string{"mariadb", "mariadb-dump"} {
		if _, err := exec.LookPath(name); err != nil {
			t.Fatalf("%s required: %v", name, err)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	random := make([]byte, 8)
	if _, err := rand.Read(random); err != nil {
		t.Fatal(err)
	}
	suffix := hex.EncodeToString(random)
	source := "toolbox_lab_src_" + suffix
	destination := "toolbox_lab_dst_" + suffix

	client := func(ctx context.Context, query string, db string) (string, error) {
		args := []string{"--protocol=socket", "--user=root", "--batch", "--skip-column-names"}
		if db != "" {
			args = append(args, "--database="+db)
		}
		args = append(args, "--execute="+query)
		cmd := exec.CommandContext(ctx, "mariadb", args...)
		data, err := cmd.CombinedOutput()
		return strings.TrimSpace(string(data)), err
	}
	cleanup := func() {
		cleanupCtx, stop := context.WithTimeout(context.Background(), 15*time.Second)
		defer stop()
		_, _ = client(cleanupCtx, "DROP DATABASE IF EXISTS `"+source+"`; DROP DATABASE IF EXISTS `"+destination+"`;", "")
	}
	t.Cleanup(cleanup)
	query := fmt.Sprintf("CREATE DATABASE `%s`; CREATE DATABASE `%s`;", source, destination)
	if out, err := client(ctx, query, ""); err != nil {
		t.Fatalf("create isolated DBs: %v: %s", err, out)
	}
	seed := "CREATE TABLE lab_records (id INT PRIMARY KEY, label VARCHAR(50)); INSERT INTO lab_records VALUES (1,'Atena'),(2,'Toolbox');"
	if out, err := client(ctx, seed, source); err != nil {
		t.Fatalf("seed lab DB: %v: %s", err, out)
	}
	result, err := NativeDump(ctx, NativeRequest{Database: source, Username: "root"})
	if err != nil {
		t.Fatalf("native Go Dump failed: %v", err)
	}
	defer os.RemoveAll(result.Directory)
	if err := Verify(result.Directory); err != nil {
		t.Fatalf("verify native dump integrity: %v", err)
	}
	f, err := os.Open(result.SQLPath)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	cmd := exec.CommandContext(ctx, "mariadb", "--protocol=socket", "--user=root", "--database="+destination)
	cmd.Stdin = f
	restoreOutput, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("native lab restore failed: %v: %s", err, restoreOutput)
	}
	selectSQL := "SELECT GROUP_CONCAT(CONCAT(id,':',label) ORDER BY id SEPARATOR ',') FROM lab_records"
	from, err := client(ctx, selectSQL, source)
	if err != nil {
		t.Fatalf("query source: %v", err)
	}
	restored, err := client(ctx, selectSQL, destination)
	if err != nil {
		t.Fatalf("query restored: %v", err)
	}
	if from != "1:Atena,2:Toolbox" || from != restored {
		t.Fatalf("restore mismatch: source=%q restored=%q", from, restored)
	}
	t.Logf("PASS native MariaDB Go Dump -> SHA256 Verify -> Restore: %d bytes", result.Size)
	// Keep backup path under /tmp, not the user's repository checkout.
	if filepath.Dir(result.Directory) != "/tmp" {
		t.Fatalf("backup escaped /tmp: %s", result.Directory)
	}
}
