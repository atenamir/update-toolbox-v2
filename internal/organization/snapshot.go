package organization

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"sort"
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
	UniqueKey  []string   `json:"unique_key,omitempty"`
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
	if len(t.Columns) == 0 {
		return t, fmt.Errorf("table %s has no visible columns", name)
	}
	if len(t.PrimaryKey) == 0 {
		t.UniqueKey, err = findUniqueKey(ctx, tx, t)
		if err != nil {
			return t, err
		}
	}
	return t, nil
}

// findUniqueKey accepts only a full, non-nullable unique index. Prefix
// indexes and nullable columns cannot identify every row reliably.
func findUniqueKey(ctx context.Context, tx *sql.Tx, t Table) ([]string, error) {
	rows, err := tx.QueryContext(ctx, "SELECT INDEX_NAME,COLUMN_NAME,SUB_PART FROM information_schema.STATISTICS WHERE TABLE_SCHEMA=DATABASE() AND TABLE_NAME=? AND NON_UNIQUE=0 ORDER BY INDEX_NAME,SEQ_IN_INDEX", t.Name)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	type index struct {
		name    string
		columns []string
		invalid bool
	}
	var indexes []index
	nonNull := map[string]bool{}
	for _, c := range t.Columns {
		nonNull[c.Name] = c.Nullable == "NO"
	}
	for rows.Next() {
		var name string
		var column sql.NullString
		var prefix sql.NullInt64
		if err := rows.Scan(&name, &column, &prefix); err != nil {
			return nil, err
		}
		if len(indexes) == 0 || indexes[len(indexes)-1].name != name {
			indexes = append(indexes, index{name: name})
		}
		i := &indexes[len(indexes)-1]
		if !column.Valid || prefix.Valid || !nonNull[column.String] {
			i.invalid = true
		}
		i.columns = append(i.columns, column.String)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for _, i := range indexes {
		if !i.invalid && len(i.columns) > 0 {
			return i.columns, nil
		}
	}
	return nil, nil
}

// V1 replaces the entire scoped row set. For keyless tables preserve the
// complete multiset, including duplicates and the distinction NULL/empty.
// Sorting raw values is independent of database collation and query order.
func canonicalizeRows(t *Table) {
	sort.Slice(t.Rows, func(i, j int) bool {
		a, b := t.Rows[i], t.Rows[j]
		for k := range a {
			if (a[k] == nil) != (b[k] == nil) {
				return a[k] == nil
			}
			if cmp := bytes.Compare(a[k], b[k]); cmp != 0 {
				return cmp < 0
			}
		}
		return false
	})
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
	limit := limits(ctx)
	for _, r := range rules {
		t, err := schema(ctx, tx, r.Table)
		if err != nil {
			return s, err
		}
		key := t.PrimaryKey
		if len(key) == 0 {
			key = t.UniqueKey
		}
		query := "SELECT " + columns(t) + " FROM " + quote(t.Name) + " WHERE " + r.Predicate
		if len(key) > 0 {
			order := make([]string, len(key))
			for i, k := range key {
				order[i] = quote(k)
			}
			query += " ORDER BY " + strings.Join(order, ",")
		}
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
			if total > limit.Rows || size > limit.Bytes/2 {
				rows.Close()
				return s, errors.New("organization snapshot exceeds staging resource limit")
			}
			t.Rows = append(t.Rows, values)
		}
		if err := errors.Join(rows.Err(), rows.Close()); err != nil {
			return s, err
		}
		if len(t.PrimaryKey) == 0 && len(t.UniqueKey) == 0 {
			canonicalizeRows(&t)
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
	return a.Name == b.Name && reflect.DeepEqual(a.Columns, b.Columns) && reflect.DeepEqual(a.PrimaryKey, b.PrimaryKey) && reflect.DeepEqual(a.UniqueKey, b.UniqueKey)
}

func checkMutationSafety(ctx context.Context, tx *sql.Tx, table string) error {
	var count int
	if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM information_schema.TRIGGERS WHERE EVENT_OBJECT_SCHEMA=DATABASE() AND EVENT_OBJECT_TABLE=?", table).Scan(&count); err != nil {
		return err
	}
	if count != 0 {
		return fmt.Errorf("restore refuses trigger-bearing table %s", table)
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
	changed := make(map[string]bool, len(mutable))
	outside := make(map[string]outsideFingerprint)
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
		if len(t.PrimaryKey) == 0 && len(t.UniqueKey) == 0 {
			// Validate the full shape above before comparing or sorting rows.
			canonicalizeRows(&t)
			want.Tables[i] = t
		}
		if reflect.DeepEqual(t.Rows, before.Tables[i].Rows) {
			continue
		}
		if !mutable[r.Table] {
			return fmt.Errorf("shared or unapproved data differs in %s", r.Table)
		}
		if r.Shared {
			return errors.New("shared table restore forbidden")
		}
		// V1 restores entire scoped row sets. For its three known keyless
		// asset relations, verify the complement as well as the target
		// rows; all other unknown indirect ownership models fail closed.
		if len(t.PrimaryKey) == 0 && len(t.UniqueKey) == 0 {
			if r.Predicate != "organization_id = ?" && !knownKeylessAssetScope(r) {
				return fmt.Errorf("keyless indirect table %s needs a verified ownership adapter", r.Table)
			}
			fingerprint, err := fingerprintOutsideScope(ctx, tx, r, id, t)
			if err != nil {
				return err
			}
			outside[r.Table] = fingerprint
		}
		if err := checkMutationSafety(ctx, tx, r.Table); err != nil {
			return err
		}
		changed[r.Table] = true
	}
	selected := map[string]bool{}
	for _, r := range rules {
		selected[r.Table] = true
	}
	inPlace := map[string][]rowUpdate{}
	for i, r := range rules {
		if !changed[r.Table] {
			continue
		}
		updates, err := planStableParentUpdates(ctx, tx, r, id, before.Tables[i], want.Tables[i], selected, changed, mutable)
		if err != nil {
			return err
		}
		if len(updates) > 0 {
			inPlace[r.Table] = updates
		}
	}
	if err := saveSafety(before); err != nil {
		return fmt.Errorf("pre-restore safety snapshot: %w", err)
	}
	for i := len(rules) - 1; i >= 0; i-- {
		r := rules[i]
		if !changed[r.Table] || len(inPlace[r.Table]) > 0 {
			continue
		}
		if err := ensureNoCascadingRows(ctx, tx, r, id); err != nil {
			return err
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
		if !changed[r.Table] {
			continue
		}
		if updates := inPlace[r.Table]; len(updates) > 0 {
			if err := applyParentUpdates(ctx, tx, updates); err != nil {
				return err
			}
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
	for i, r := range rules {
		expected, ok := outside[r.Table]
		if !ok {
			continue
		}
		actual, err := fingerprintOutsideScope(ctx, tx, r, id, after.Tables[i])
		if err != nil {
			return err
		}
		if actual != expected {
			return fmt.Errorf("outside-tenant rows changed in %s; transaction aborted", r.Table)
		}
	}
	if err := tx.Commit(); err != nil {
		return errors.Join(ErrCommitUncertain, err)
	}
	return nil
}

func Encode(s Snapshot) ([]byte, error) { return EncodeContext(context.Background(), s) }

func EncodeContext(ctx context.Context, s Snapshot) ([]byte, error) {
	b, err := json.Marshal(s)
	if err != nil {
		return nil, err
	}
	if len(b) > limits(ctx).Bytes {
		return nil, errors.New("snapshot exceeds size limit")
	}
	return b, nil
}
