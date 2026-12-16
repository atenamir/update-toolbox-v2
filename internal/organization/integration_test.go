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
	// V1 restores whole tenant row sets, including duplicate keyless rows.
	sqlRun("CREATE TABLE user_organization (organization_id BIGINT UNSIGNED NOT NULL, payload VARBINARY(100)) ENGINE=InnoDB")
	sqlRun("INSERT INTO user_organization VALUES (1,NULL),(1,X''),(1,X'000A'),(1,X'000A'),(2,'other')")
	keyless, writeKeyless, err := Select([]string{"user_organization"}, []string{"user_organization"})
	if err != nil {
		t.Fatal(err)
	}
	keylessSnapshot, err := Backup(ctx, db, "toolbox_lab", 1, keyless)
	if err != nil || len(keylessSnapshot.Tables[0].Rows) != 4 {
		t.Fatalf("keyless backup: %v", err)
	}
	sqlRun("DELETE FROM user_organization WHERE organization_id=1")
	sqlRun("INSERT INTO user_organization VALUES (1,'changed')")
	if err := Restore(ctx, db, "toolbox_lab", 1, keyless, writeKeyless, keylessSnapshot, save); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM user_organization WHERE organization_id=1 AND payload=X'000A'").Scan(&n); err != nil || n != 2 {
		t.Fatalf("duplicate rows not preserved: %d %v", n, err)
	}
	if err := db.QueryRowContext(ctx, "SELECT payload FROM user_organization WHERE organization_id=2").Scan(&other); err != nil || other != "other" {
		t.Fatal("foreign tenant changed during keyless restore", err)
	}
	sqlRun("CREATE TABLE asset_categorization_services (organization_id BIGINT UNSIGNED NOT NULL, code VARBINARY(20) NOT NULL, UNIQUE KEY tenant_code (organization_id,code)) ENGINE=InnoDB")
	sqlRun("INSERT INTO asset_categorization_services VALUES (1,'A'),(2,'B')")
	unique, writeUnique, err := Select([]string{"asset_categorization_services"}, []string{"asset_categorization_services"})
	if err != nil {
		t.Fatal(err)
	}
	uniqueSnapshot, err := Backup(ctx, db, "toolbox_lab", 1, unique)
	if err != nil || len(uniqueSnapshot.Tables[0].UniqueKey) != 2 {
		t.Fatalf("unique key not recognized: %v", err)
	}
	sqlRun("UPDATE asset_categorization_services SET code='changed' WHERE organization_id=1")
	if err := Restore(ctx, db, "toolbox_lab", 1, unique, writeUnique, uniqueSnapshot, save); err != nil {
		t.Fatal(err)
	}
	sqlRun("UPDATE asset_categorization_services SET code='trigger-change' WHERE organization_id=1")
	sqlRun("CREATE TRIGGER asset_categorization_services_guard BEFORE DELETE ON asset_categorization_services FOR EACH ROW SET @toolbox_trigger_guard=1")
	if err := Restore(ctx, db, "toolbox_lab", 1, unique, writeUnique, uniqueSnapshot, save); err == nil {
		t.Fatal("trigger-bearing table mutation accepted")
	}
	if err := db.QueryRowContext(ctx, "SELECT code FROM asset_categorization_services WHERE organization_id=1").Scan(&own); err != nil || own != "trigger-change" {
		t.Fatal("trigger rejection did not preserve current row", err)
	}
	// A forged keyless row outside the requested tenant must cause rollback.
	keylessSnapshot.Tables[0].Rows[0][0] = []byte("2")
	if err := Restore(ctx, db, "toolbox_lab", 1, keyless, writeKeyless, keylessSnapshot, save); err == nil {
		t.Fatal("foreign keyless row was accepted")
	}
	if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM user_organization WHERE organization_id=2").Scan(&n); err != nil || n != 1 {
		t.Fatalf("foreign tenant changed after failed keyless restore: %d %v", n, err)
	}
	// A declared cascade is safe only when approved children have been
	// removed explicitly. Never implicitly delete an outside-scope row.
	sqlRun("CREATE TABLE standard (id BIGINT PRIMARY KEY, organization_id BIGINT UNSIGNED NOT NULL, payload VARBINARY(100)) ENGINE=InnoDB")
	sqlRun("CREATE TABLE domain (id BIGINT PRIMARY KEY, standard_id BIGINT NOT NULL, payload VARBINARY(100), FOREIGN KEY (standard_id) REFERENCES standard(id) ON DELETE CASCADE) ENGINE=InnoDB")
	sqlRun("INSERT INTO standard VALUES (100,1,'original'),(200,2,'other')")
	sqlRun("INSERT INTO domain VALUES (101,100,'original-child'),(201,200,'other-child')")
	cascade, writeCascade, err := Select([]string{"standard", "domain"}, []string{"standard", "domain"})
	if err != nil {
		t.Fatal(err)
	}
	cascadeSnapshot, err := Backup(ctx, db, "toolbox_lab", 1, cascade)
	if err != nil {
		t.Fatal(err)
	}
	sqlRun("UPDATE standard SET payload='changed' WHERE id=100")
	sqlRun("UPDATE domain SET payload='changed-child' WHERE id=101")
	if err := Restore(ctx, db, "toolbox_lab", 1, cascade, writeCascade, cascadeSnapshot, save); err != nil {
		t.Fatal(err)
	}
	// A stable parent payload can be restored without deleting an unchanged child.
	sqlRun("UPDATE standard SET payload='parent-only-change' WHERE id=100")
	if err := Restore(ctx, db, "toolbox_lab", 1, cascade, writeCascade, cascadeSnapshot, save); err != nil {
		t.Fatal("stable parent restore", err)
	}
	if err := db.QueryRowContext(ctx, "SELECT payload FROM domain WHERE id=101").Scan(&own); err != nil || own != "original-child" {
		t.Fatal("unchanged child affected", err)
	}
	sqlRun("CREATE TABLE external_reference (id INT PRIMARY KEY, standard_id BIGINT NOT NULL, FOREIGN KEY (standard_id) REFERENCES standard(id) ON DELETE CASCADE) ENGINE=InnoDB")
	sqlRun("INSERT INTO external_reference VALUES (1,100)")
	sqlRun("UPDATE standard SET payload='second' WHERE id=100")
	sqlRun("UPDATE domain SET payload='second-child' WHERE id=101")
	if err := Restore(ctx, db, "toolbox_lab", 1, cascade, writeCascade, cascadeSnapshot, save); err == nil {
		t.Fatal("unapproved cascade was accepted")
	}
	if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM external_reference WHERE id=1").Scan(&n); err != nil || n != 1 {
		t.Fatal("external reference changed", err)
	}
	if err := db.QueryRowContext(ctx, "SELECT payload FROM domain WHERE id=101").Scan(&own); err != nil || own != "second-child" {
		t.Fatal("child delete was not rolled back", err)
	}
	if err := db.QueryRowContext(ctx, "SELECT payload FROM domain WHERE id=201").Scan(&other); err != nil || other != "other-child" {
		t.Fatal("other tenant changed", err)
	}
	// The actual V1 asset relationship predicates own the association
	// through rm_asset. Duplicate keyless links are part of the row set.
	sqlRun("CREATE TABLE rm_asset (id BIGINT PRIMARY KEY, organization_id BIGINT UNSIGNED NOT NULL) ENGINE=InnoDB")
	sqlRun("INSERT INTO rm_asset VALUES (1000,1),(2000,2)")
	sqlRun("CREATE TABLE request_asset (asset_id BIGINT NOT NULL, request_id BIGINT NOT NULL, FOREIGN KEY (asset_id) REFERENCES rm_asset(id)) ENGINE=InnoDB")
	sqlRun("CREATE TABLE mga_outcome_criteria_asset (rm_asset_id BIGINT NOT NULL, criteria_id BIGINT NOT NULL, FOREIGN KEY (rm_asset_id) REFERENCES rm_asset(id)) ENGINE=InnoDB")
	sqlRun("INSERT INTO request_asset VALUES (1000,5),(1000,5),(2000,6)")
	sqlRun("INSERT INTO mga_outcome_criteria_asset VALUES (1000,7),(2000,8)")
	links, writeLinks, err := Select([]string{"request_asset", "mga_outcome_criteria_asset"}, []string{"request_asset", "mga_outcome_criteria_asset"})
	if err != nil {
		t.Fatal(err)
	}
	linkSnapshot, err := Backup(ctx, db, "toolbox_lab", 1, links)
	if err != nil {
		t.Fatal(err)
	}
	sqlRun("UPDATE request_asset SET request_id=9 WHERE asset_id=1000")
	sqlRun("DELETE FROM mga_outcome_criteria_asset WHERE rm_asset_id=1000")
	if err := Restore(ctx, db, "toolbox_lab", 1, links, writeLinks, linkSnapshot, save); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM request_asset WHERE asset_id=1000 AND request_id=5").Scan(&n); err != nil || n != 2 {
		t.Fatal("duplicate asset links not restored", err)
	}
	linkSnapshot.Tables[0].Rows[0][0] = []byte("2000")
	if err := Restore(ctx, db, "toolbox_lab", 1, links, writeLinks, linkSnapshot, save); err == nil {
		t.Fatal("foreign organization asset link accepted")
	}
	if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM request_asset WHERE asset_id=2000").Scan(&n); err != nil || n != 1 {
		t.Fatal("foreign asset links changed", err)
	}
	// The threat relationship has the same V1 ownership model as asset
	// relationships. A keyless deployed schema is restored as a multiset while
	// the outside-tenant fingerprint remains unchanged.
	sqlRun("CREATE TABLE mga_threat (id BIGINT PRIMARY KEY, organization_id BIGINT UNSIGNED NOT NULL) ENGINE=InnoDB")
	sqlRun("CREATE TABLE mga_outcome_criteria_threat (mga_threat_id BIGINT NOT NULL, criteria_id BIGINT NOT NULL, FOREIGN KEY (mga_threat_id) REFERENCES mga_threat(id)) ENGINE=InnoDB")
	sqlRun("INSERT INTO mga_threat VALUES (3000,1),(4000,2)")
	sqlRun("INSERT INTO mga_outcome_criteria_threat VALUES (3000,10),(3000,10),(4000,20)")
	threatRules, threatMutable, err := Select([]string{"mga_outcome_criteria_threat"}, []string{"mga_outcome_criteria_threat"})
	if err != nil {
		t.Fatal(err)
	}
	threatSnapshot, err := Backup(ctx, db, "toolbox_lab", 1, threatRules)
	if err != nil {
		t.Fatal(err)
	}
	sqlRun("DELETE FROM mga_outcome_criteria_threat WHERE mga_threat_id=3000")
	sqlRun("INSERT INTO mga_outcome_criteria_threat VALUES (3000,11)")
	if err := Restore(ctx, db, "toolbox_lab", 1, threatRules, threatMutable, threatSnapshot, save); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM mga_outcome_criteria_threat WHERE mga_threat_id=3000 AND criteria_id=10").Scan(&n); err != nil || n != 2 {
		t.Fatal("duplicate threat links not restored", err)
	}
	threatSnapshot.Tables[0].Rows[0][0] = []byte("4000")
	if err := Restore(ctx, db, "toolbox_lab", 1, threatRules, threatMutable, threatSnapshot, save); err == nil {
		t.Fatal("foreign organization threat link accepted")
	}
	if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM mga_outcome_criteria_threat WHERE mga_threat_id=4000 AND criteria_id=20").Scan(&n); err != nil || n != 1 {
		t.Fatal("foreign threat links changed", err)
	}
	// Shared users are verification-only. A user related to both tenants must
	// never be overwritten by an organization restore.
	sqlRun("CREATE TABLE users_relational (organization_id BIGINT UNSIGNED NOT NULL, user_id BIGINT UNSIGNED NOT NULL) ENGINE=InnoDB")
	sqlRun("CREATE TABLE users_info (id BIGINT UNSIGNED PRIMARY KEY, payload VARBINARY(100)) ENGINE=InnoDB")
	sqlRun("INSERT INTO users_relational VALUES (1,500),(2,500),(2,600)")
	sqlRun("INSERT INTO users_info VALUES (500,'shared-original'),(600,'other-user')")
	userRules, userMutable, err := Select([]string{"users_relational", "users_info"}, []string{"users_relational"})
	if err != nil {
		t.Fatal(err)
	}
	userSnapshot, err := Backup(ctx, db, "toolbox_lab", 1, userRules)
	if err != nil {
		t.Fatal(err)
	}
	sqlRun("DELETE FROM users_relational WHERE organization_id=1")
	sqlRun("INSERT INTO users_relational VALUES (1,700)")
	sqlRun("UPDATE users_info SET payload='shared-changed' WHERE id=500")
	if err := Restore(ctx, db, "toolbox_lab", 1, userRules, userMutable, userSnapshot, save); err == nil {
		t.Fatal("shared users_info mutation accepted")
	}
	if err := db.QueryRowContext(ctx, "SELECT user_id FROM users_relational WHERE organization_id=1").Scan(&n); err != nil || n != 700 {
		t.Fatal("shared verification failure did not roll back tenant restore", err)
	}
	sqlRun("UPDATE users_info SET payload='shared-original' WHERE id=500")
	if err := Restore(ctx, db, "toolbox_lab", 1, userRules, userMutable, userSnapshot, save); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM users_relational WHERE organization_id=2 AND user_id IN (500,600)").Scan(&n); err != nil || n != 2 {
		t.Fatal("other tenant shared-user relations changed", err)
	}
}
