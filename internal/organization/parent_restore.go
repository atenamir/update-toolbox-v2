package organization

import (
	"context"
	"database/sql"
	"fmt"
	"reflect"
	"strings"
)

type rowUpdate struct {
	query string
	args  []any
}

// planStableParentUpdates avoids delete/reinsert of a stable parent when
// that would invalidate an unchanged child. Only direct tenant-owned rows
// with unchanged PKs and referenced columns are eligible. Unknown incoming
// dependencies, triggers and ownership changes remain fail-closed.
func planStableParentUpdates(ctx context.Context, tx *sql.Tx, r Rule, id uint64, before, want Table, selected, changed, mutable map[string]bool) ([]rowUpdate, error) {
	if r.Predicate != "organization_id = ?" || len(before.PrimaryKey) == 0 || len(before.Rows) != len(want.Rows) {
		return nil, nil
	}
	rows, err := tx.QueryContext(ctx, "SELECT TABLE_SCHEMA,TABLE_NAME,REFERENCED_COLUMN_NAME FROM information_schema.KEY_COLUMN_USAGE WHERE REFERENCED_TABLE_SCHEMA=DATABASE() AND REFERENCED_TABLE_NAME=?", r.Table)
	if err != nil {
		return nil, err
	}
	protected := map[string]bool{"organization_id": true}
	for _, k := range before.PrimaryKey {
		protected[k] = true
	}
	var database string
	hasUnchanged, allApproved := false, true
	for rows.Next() {
		var schema, child, column string
		if err := rows.Scan(&schema, &child, &column); err != nil {
			rows.Close()
			return nil, err
		}
		protected[column] = true
		if database == "" {
			database = schema
		}
		if schema != database || !selected[child] || !mutable[child] {
			allApproved = false
		}
		if selected[child] && mutable[child] && !changed[child] {
			hasUnchanged = true
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	var currentDB string
	if err := tx.QueryRowContext(ctx, "SELECT DATABASE()").Scan(&currentDB); err != nil {
		return nil, err
	}
	if !allApproved || !hasUnchanged || database != currentDB {
		return nil, nil
	}
	var updates []rowUpdate
	for i, old := range before.Rows {
		next := want.Rows[i]
		var set, keys []string
		var values, keyArgs []any
		for j, c := range before.Columns {
			if protected[c.Name] && !reflect.DeepEqual(old[j], next[j]) {
				return nil, nil
			}
			for _, k := range before.PrimaryKey {
				if c.Name == k {
					keys = append(keys, quote(k)+"=?")
					keyArgs = append(keyArgs, sqlValue(old[j]))
				}
			}
			if !reflect.DeepEqual(old[j], next[j]) {
				set = append(set, quote(c.Name)+"=?")
				values = append(values, sqlValue(next[j]))
			}
		}
		if len(set) == 0 {
			continue
		}
		values = append(values, argsFor(r, id)...)
		values = append(values, keyArgs...)
		updates = append(updates, rowUpdate{"UPDATE " + quote(r.Table) + " SET " + strings.Join(set, ",") + " WHERE (" + r.Predicate + ") AND " + strings.Join(keys, " AND "), values})
	}
	return updates, nil
}
func sqlValue(v []byte) any {
	if v == nil {
		return nil
	}
	return v
}
func applyParentUpdates(ctx context.Context, tx *sql.Tx, updates []rowUpdate) error {
	for _, u := range updates {
		res, err := tx.ExecContext(ctx, u.query, u.args...)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil || n != 1 {
			return fmt.Errorf("stable parent update did not affect exactly one row")
		}
	}
	return nil
}
