package organization

import (
	"context"
	"database/sql"
	"os"
	"testing"
	"time"

	_ "github.com/go-sql-driver/mysql"
)

func TestMariaDBTenantIsolationAndTransactionalRollback(t *testing.T) {
	dsn := os.Getenv("TOOLBOX_ORG_TEST_DSN")
	if dsn == "" {
		t.Skip("disposable MariaDB integration only")
	}
	db, err := sql.Open("mysql", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	for {
		if err := db.PingContext(ctx); err == nil {
			break
		}
		if ctx.Err() != nil {
			t.Fatal(ctx.Err())
		}
		time.Sleep(time.Second)
	}
	sqlRun := func(q string) {
		t.Helper()
		if _, err := db.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	sqlRun("CREATE TABLE organization (id BIGINT UNSIGNED PRIMARY KEY)")
	sqlRun("CREATE TABLE section (id BIGINT PRIMARY KEY, organization_id BIGINT UNSIGNED NOT NULL, payload VARBINARY(100), CONSTRAINT fk_section_org FOREIGN KEY (organization_id) REFERENCES organization(id))")
	sqlRun("INSERT INTO organization VALUES (1),(2)")
	sqlRun("INSERT INTO section VALUES (10,1,X'000A'),(20,2,'other')")
	rules, mutable, err := Select([]string{"section"}, []string{"section"})
	if err != nil {
		t.Fatal(err)
	}
	s, err := Backup(ctx, db, "toolbox_lab", 1, rules)
	if err != nil {
		t.Fatal(err)
	}
	sqlRun("UPDATE section SET payload='changed' WHERE id=10")
	var safety Snapshot
	save := func(v Snapshot) error { safety = v; return nil }
	if err := Restore(ctx, db, "toolbox_lab", 1, rules, mutable, s, save); err != nil {
		t.Fatal(err)
	}
	if len(safety.Tables) != 1 || string(safety.Tables[0].Rows[0][2]) != "changed" {
		t.Fatal("missing pre-restore safety snapshot")
	}
	var other string
	if err := db.QueryRowContext(ctx, "SELECT payload FROM section WHERE id=20").Scan(&other); err != nil || other != "other" {
		t.Fatal("other tenant changed", err)
	}
	sqlRun("UPDATE section SET payload='second' WHERE id=10")
	bad := s
	bad.Tables[0].Rows[0][0] = []byte("20")
	if err := Restore(ctx, db, "toolbox_lab", 1, rules, mutable, bad, save); err == nil {
		t.Fatal("foreign tenant primary-key collision accepted")
	}
	var own string
	if err := db.QueryRowContext(ctx, "SELECT payload FROM section WHERE id=10").Scan(&own); err != nil || own != "second" {
		t.Fatal("failed restore did not roll back", err)
	}
	if err := db.QueryRowContext(ctx, "SELECT payload FROM section WHERE id=20").Scan(&other); err != nil || other != "other" {
		t.Fatal("foreign tenant changed on failure", err)
	}
}
