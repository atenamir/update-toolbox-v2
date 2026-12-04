package organization

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
)

const MaxSnapshotBytes = 64 << 20
const maxRows = 200000

var ErrCommitUncertain = errors.New("organization restore commit outcome uncertain; inspect database offline")

type Column struct {
	Name      string         `json:"name"`
	Type      string         `json:"type"`
	Nullable  string         `json:"nullable"`
	Extra     string         `json:"extra"`
	Collation string         `json:"collation"`
	Default   sql.NullString `json:"default"`
}

type Table struct {
	Name       string     `json:"name"`
	Columns    []Column   `json:"columns"`
	PrimaryKey []string   `json:"primary_key"`
	Rows       [][][]byte `json:"rows"`
}

type Snapshot struct {
	Format         int     `json:"format"`
	OrganizationID uint64  `json:"organization_id"`
	Database       string  `json:"database"`
	Tables         []Table `json:"tables"`
}

func verifyDatabase(ctx context.Context, tx *sql.Tx, database string, id uint64) error {
	var actual string
	var fk, unique int
	var mode string
	if err := tx.QueryRowContext(ctx, "SELECT DATABASE(),@@foreign_key_checks,@@unique_checks,@@sql_mode").Scan(&actual, &fk, &unique, &mode); err != nil {
		return err
	}
	if actual != database || fk != 1 || unique != 1 || (!strings.Contains(mode, "STRICT_TRANS_TABLES") && !strings.Contains(mode, "STRICT_ALL_TABLES")) {
		return errors.New("wrong database or unsafe session constraints")
	}
	var count int
	if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM information_schema.TABLES WHERE TABLE_SCHEMA=DATABASE() AND TABLE_TYPE='BASE TABLE' AND ENGINE<>'InnoDB'").Scan(&count); err != nil {
		return err
	}
	if count != 0 {
		return errors.New("organization operations require transactional InnoDB tables")
	}
	var found uint64
	if err := tx.QueryRowContext(ctx, "SELECT id FROM organization WHERE id=?", id).Scan(&found); err != nil || found != id {
		return errors.New("organization does not exist")
	}
	return nil
}

func schema(ctx context.Context, tx *sql.Tx, name string) (Table, error) {
	t := Table{Name: name, Columns: []Column{}, PrimaryKey: []string{}, Rows: [][][]byte{}}
	var engine string
	if err := tx.QueryRowContext(ctx, "SELECT ENGINE FROM information_schema.TABLES WHERE TABLE_SCHEMA=DATABASE() AND TABLE_NAME=? AND TABLE_TYPE='BASE TABLE'", name).Scan(&engine); err != nil || engine != "InnoDB" {
		return t, fmt.Errorf("transactional table required: %s", name)
	}
	rows, err := tx.QueryContext(ctx, "SELECT COLUMN_NAME,COLUMN_TYPE,IS_NULLABLE,EXTRA,COALESCE(COLLATION_NAME,''),COLUMN_DEFAULT FROM information_schema.COLUMNS WHERE TABLE_SCHEMA=DATABASE() AND TABLE_NAME=? ORDER BY ORDINAL_POSITION", name)
	if err != nil {
		return t, err
	}
	for rows.Next() {
		var c Column
		if err := rows.Scan(&c.Name, &c.Type, &c.Nullable, &c.Extra, &c.Collation, &c.Default); err != nil {
			rows.Close()
			return t, err
		}
		if strings.Contains(strings.ToUpper(c.Extra), "GENERATED") || strings.Contains(strings.ToUpper(c.Type), "GEOMETRY") {
			rows.Close()
			return t, fmt.Errorf("unsupported generated or spatial column in %s", name)
		}
		t.Columns = append(t.Columns, c)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return t, err
	}
	keys, err := tx.QueryContext(ctx, "SELECT COLUMN_NAME FROM information_schema.KEY_COLUMN_USAGE WHERE TABLE_SCHEMA=DATABASE() AND TABLE_NAME=? AND CONSTRAINT_NAME='PRIMARY' ORDER BY ORDINAL_POSITION", name)
	if err != nil {
		return t, err
	}
	for keys.Next() {
		var key string
		if err := keys.Scan(&key); err != nil {
			keys.Close()
			return t, err
		}
		t.PrimaryKey = append(t.PrimaryKey, key)
	}
	if err := errors.Join(keys.Err(), keys.Close()); err != nil {
		return t, err
	}
	if len(t.Columns) == 0 || len(t.PrimaryKey) == 0 {
		return t, fmt.Errorf("table %s needs a primary key for deterministic restore", name)
	}
	return t, nil
}

func columns(t Table) string {
	a := make([]string, len(t.Columns))
	for i, c := range t.Columns {
		a[i] = quote(c.Name)
	}
	return strings.Join(a, ",")
}

func capture(ctx context.Context, tx *sql.Tx, database string, id uint64, rules []Rule) (Snapshot, error) {
	s := Snapshot{Format: 1, OrganizationID: id, Database: database, Tables: []Table{}}
	if err := verifyDatabase(ctx, tx, database, id); err != nil {
		return s, err
	}
	total, size := 0, 0
	for _, r := range rules {
		t, err := schema(ctx, tx, r.Table)
		if err != nil {
			return s, err
		}
		pk := make([]string, len(t.PrimaryKey))
		for i, k := range t.PrimaryKey {
			pk[i] = quote(k)
		}
		query := "SELECT " + columns(t) + " FROM " + quote(t.Name) + " WHERE " + r.Predicate + " ORDER BY " + strings.Join(pk, ",")
		rows, err := tx.QueryContext(ctx, query, argsFor(r, id)...)
		if err != nil {
			return s, fmt.Errorf("read %s: %w", t.Name, err)
		}
		for rows.Next() {
			values := make([][]byte, len(t.Columns))
			dest := make([]any, len(values))
			for i := range values {
				dest[i] = &values[i]
			}
			if err := rows.Scan(dest...); err != nil {
				rows.Close()
				return s, err
			}
			total++
			for _, v := range values {
				size += len(v) + 16
			}
			if total > maxRows || size > MaxSnapshotBytes/2 {
				rows.Close()
				return s, errors.New("organization snapshot exceeds staging resource limit")
			}
			t.Rows = append(t.Rows, values)
		}
		if err := errors.Join(rows.Err(), rows.Close()); err != nil {
			return s, err
		}
		s.Tables = append(s.Tables, t)
	}
	return s, nil
}

func Backup(ctx context.Context, db *sql.DB, database string, id uint64, rules []Rule) (Snapshot, error) {
	tx, err := db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelSerializable, ReadOnly: true})
	if err != nil {
		return Snapshot{}, err
	}
	defer tx.Rollback()
	s, err := capture(ctx, tx, database, id, rules)
	if err != nil {
		return s, err
	}
	return s, tx.Commit()
}

func sameSchema(a, b Table) bool {
	return a.Name == b.Name && reflect.DeepEqual(a.Columns, b.Columns) && reflect.DeepEqual(a.PrimaryKey, b.PrimaryKey)
}

func checkMutationSafety(ctx context.Context, tx *sql.Tx, table string) error {
	var count int
	if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM information_schema.TRIGGERS WHERE EVENT_OBJECT_SCHEMA=DATABASE() AND EVENT_OBJECT_TABLE=?", table).Scan(&count); err != nil {
		return err
	}
	if count != 0 {
		return fmt.Errorf("restore refuses trigger-bearing table %s", table)
	}
	// Never permit a scoped DELETE to cascade into another tenant/table.
	if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM information_schema.REFERENTIAL_CONSTRAINTS WHERE UNIQUE_CONSTRAINT_SCHEMA=DATABASE() AND REFERENCED_TABLE_NAME=? AND (DELETE_RULE NOT IN ('RESTRICT','NO ACTION') OR UPDATE_RULE NOT IN ('RESTRICT','NO ACTION'))", table).Scan(&count); err != nil {
		return err
	}
	if count != 0 {
		return fmt.Errorf("restore refuses cascading relationships for %s", table)
	}
	return nil
}

// Restore replaces only explicitly approved V1 tenant rows in one transaction.
// Shared rows are compared, never deleted or overwritten. FK/unique checks stay
// enabled; any collision, scope discrepancy or failure aborts all DML.
func Restore(ctx context.Context, db *sql.DB, database string, id uint64, rules []Rule, mutable map[string]bool, want Snapshot, saveSafety func(Snapshot) error) error {
	if want.Format != 1 || want.OrganizationID != id || want.Database != database || len(want.Tables) != len(rules) || len(mutable) == 0 || saveSafety == nil {
		return errors.New("backup identity or approved restore scope mismatch")
	}
	tx, err := db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelSerializable})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	before, err := capture(ctx, tx, database, id, rules)
	if err != nil {
		return err
	}
	for i, r := range rules {
		t := want.Tables[i]
		if !sameSchema(t, before.Tables[i]) || t.Name != r.Table {
			return fmt.Errorf("backup schema changed for %s", r.Table)
		}
		for _, row := range t.Rows {
			if len(row) != len(t.Columns) {
				return errors.New("invalid backup row shape")
			}
		}
		if !mutable[r.Table] {
			if !reflect.DeepEqual(t.Rows, before.Tables[i].Rows) {
				return fmt.Errorf("shared or unapproved data differs in %s", r.Table)
			}
			continue
		}
		if r.Shared {
			return errors.New("shared table restore forbidden")
		}
		if err := checkMutationSafety(ctx, tx, r.Table); err != nil {
			return err
		}
	}
	if err := saveSafety(before); err != nil {
		return fmt.Errorf("pre-restore safety snapshot: %w", err)
	}
	for i := len(rules) - 1; i >= 0; i-- {
		r := rules[i]
		if !mutable[r.Table] {
			continue
		}
		res, err := tx.ExecContext(ctx, "DELETE FROM "+quote(r.Table)+" WHERE "+r.Predicate, argsFor(r, id)...)
		if err != nil {
			return fmt.Errorf("delete %s: %w", r.Table, err)
		}
		n, err := res.RowsAffected()
		if err != nil || n != int64(len(before.Tables[i].Rows)) {
			return fmt.Errorf("restore delete scope changed in %s", r.Table)
		}
	}
	for i, r := range rules {
		if !mutable[r.Table] {
			continue
		}
		t := want.Tables[i]
		marks := strings.TrimSuffix(strings.Repeat("?,", len(t.Columns)), ",")
		query := "INSERT INTO " + quote(r.Table) + " (" + columns(t) + ") VALUES (" + marks + ")"
		for _, row := range t.Rows {
			args := make([]any, len(row))
			for j, v := range row {
				if v != nil {
					args[j] = v
				}
			}
			if _, err := tx.ExecContext(ctx, query, args...); err != nil {
				return fmt.Errorf("insert %s: %w", r.Table, err)
			}
		}
	}
	after, err := capture(ctx, tx, database, id, rules)
	if err != nil {
		return err
	}
	if !reflect.DeepEqual(want, after) {
		return errors.New("restored rows differ from tenant snapshot; transaction aborted")
	}
	if err := tx.Commit(); err != nil {
		return errors.Join(ErrCommitUncertain, err)
	}
	return nil
}

func Encode(s Snapshot) ([]byte, error) {
	b, err := json.Marshal(s)
	if err != nil {
		return nil, err
	}
	if len(b) > MaxSnapshotBytes {
		return nil, errors.New("snapshot exceeds size limit")
	}
	return b, nil
}
