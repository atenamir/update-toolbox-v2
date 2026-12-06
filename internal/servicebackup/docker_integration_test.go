package servicebackup

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/atenamir/update-toolbox-v2/internal/runtimeconfig"
)

func TestDockerOperationSnapshotRestoreIntegration(t *testing.T) {
	if os.Getenv("TOOLBOX_DB_INTEGRATION") != "1" || runtime.GOOS != "linux" {
		t.Skip("isolated Docker fixture opt-in")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	root := t.TempDir()
	project := fmt.Sprintf("toolboxsvc%d", time.Now().UnixNano())
	compose := filepath.Join(root, "compose.yaml")
	if err := os.WriteFile(compose, []byte("name: "+project+"\nservices:\n  db:\n    image: mariadb:11.4\n    environment:\n      MARIADB_ROOT_PASSWORD: disposable-root\n      MARIADB_DATABASE: lab_service\n      MARIADB_USER: toolbox\n      MARIADB_PASSWORD: disposable-user\n    healthcheck:\n      test: ['CMD', 'healthcheck.sh', '--connect', '--innodb_initialized']\n      interval: 2s\n      timeout: 5s\n      retries: 45\n"), 0600); err != nil {
		t.Fatal(err)
	}
	dc := func(ctx context.Context, args ...string) (string, error) {
		cmd := exec.CommandContext(ctx, "docker", append([]string{"compose", "-f", compose}, args...)...)
		cmd.Env = append(os.Environ(), "MYSQL_PWD=disposable-user")
		out, err := cmd.CombinedOutput()
		return strings.TrimSpace(string(out)), err
	}
	t.Cleanup(func() {
		c, stop := context.WithTimeout(context.Background(), 30*time.Second)
		defer stop()
		_, _ = dc(c, "down", "--volumes", "--remove-orphans")
	})
	if out, err := dc(ctx, "up", "-d", "--wait", "--wait-timeout", "120"); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	sql := func(query string) string {
		t.Helper()
		out, err := dc(ctx, "exec", "-T", "-e", "MYSQL_PWD", "db", "mariadb", "-utoolbox", "-N", "lab_service", "-e", query)
		if err != nil {
			t.Fatalf("%v %s", err, out)
		}
		return out
	}
	sql("CREATE TABLE records(id INT PRIMARY KEY, label VARCHAR(32) NOT NULL DEFAULT 'fixture', CONSTRAINT positive_id CHECK (id>0)); INSERT INTO records(id) VALUES (1),(2); CREATE VIEW record_view AS SELECT id FROM records; CREATE PROCEDURE count_records() SELECT COUNT(*) FROM records;")
	storage := filepath.Join(root, "storage")
	if err := os.Mkdir(storage, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(storage, "record.txt"), []byte("source"), 0600); err != nil {
		t.Fatal(err)
	}
	durable, err := os.MkdirTemp(".", ".durable-integration-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(durable)
	durable, err = filepath.Abs(durable)
	if err != nil {
		t.Fatal(err)
	}
	cfg := runtimeconfig.Default()
	cfg.DurableBackupDir = durable
	cfg.Services = map[string]runtimeconfig.ServiceInventory{"baadbaan": {StorageApp: storage, ComposeFile: compose, DatabaseService: "db", DatabaseHost: "db", DatabasePort: "3306", DatabaseName: "lab_service", DatabaseUser: "toolbox", PasswordEnv: "TOOLBOX_FIXTURE_DB_PASSWORD"}}
	t.Setenv("TOOLBOX_FIXTURE_DB_PASSWORD", "disposable-user")
	dir, err := CreateFromHostDockerDurable(ctx, cfg, "baadbaan", "operation-fixture", "1.0.0")
	if err != nil {
		t.Fatal(err)
	}
	sql("ALTER TABLE records ADD COLUMN migrated INT; DELETE FROM records WHERE id=2; DROP VIEW record_view; DROP PROCEDURE count_records;")
	if err := os.WriteFile(filepath.Join(storage, "record.txt"), []byte("changed"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := RestoreDatabaseFromOperation(ctx, cfg, "baadbaan", "wrong-operation", "1.0.0"); err == nil {
		t.Fatal("wrong operation restored")
	}
	sql("CREATE TABLE unexpected_migration(id INT);")
	if err := RestoreDatabaseFromOperation(ctx, cfg, "baadbaan", "operation-fixture", "1.0.0"); err == nil || !strings.Contains(err.Error(), "unexpected database objects") {
		t.Fatalf("unexpected object accepted: %v", err)
	}
	if sql("SELECT COUNT(*) FROM records;") != "1" {
		t.Fatal("SQL ran despite rejected inventory")
	}
	// The guarded hook must not allow import if an unexpected object remains.
	if err := RestoreDatabaseWithReconcile(ctx, cfg, "baadbaan", "operation-fixture", "1.0.0", func(context.Context) error { return nil }); err == nil {
		t.Fatal("no-op schema hook bypassed inventory")
	}
	if sql("SELECT COUNT(*) FROM records;") != "1" {
		t.Fatal("SQL ran despite ineffective reconciliation")
	}
	// An unrelated object cannot authorize execution of the hook.
	calls := 0
	if err := RestoreDatabaseWithApprovedReconcile(ctx, cfg, "baadbaan", "operation-fixture", "1.0.0", []string{"TABLE:BASE TABLE:6F74686572"}, func(context.Context) error { calls++; return nil }); err == nil || calls != 0 {
		t.Fatal("unapproved migration hook executed")
	}
	// Only the fixture operator approves removal of this known disposable object.
	approved := []string{"TABLE:BASE TABLE:" + strings.ToUpper(fmt.Sprintf("%x", "unexpected_migration"))}
	if err := RestoreDatabaseWithApprovedReconcile(ctx, cfg, "baadbaan", "operation-fixture", "1.0.0", approved, func(context.Context) error {
		calls++
		sql("DROP TABLE unexpected_migration;")
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Fatal("schema reconcile hook not invoked exactly once")
	}
	if sql("SELECT COUNT(*) FROM records;") != "2" {
		t.Fatal("database rows not restored")
	}
	if sql("SELECT COUNT(*) FROM information_schema.columns WHERE table_schema=DATABASE() AND table_name='records' AND column_name='migrated';") != "0" {
		t.Fatal("database schema not restored")
	}
	if sql("SELECT COUNT(*) FROM record_view;") != "2" {
		t.Fatal("view not restored")
	}
	if sql("CALL count_records();") != "2" {
		t.Fatal("procedure not restored")
	}
	recovered, err := RestoreStorageToCopy(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(filepath.Dir(filepath.Dir(recovered)))
	data, err := os.ReadFile(filepath.Join(recovered, "record.txt"))
	if err != nil || string(data) != "source" {
		t.Fatalf("storage restore: %q %v", data, err)
	}
	t.Log("PASS durable operation snapshot -> real MariaDB restore + private storage restore")
}
