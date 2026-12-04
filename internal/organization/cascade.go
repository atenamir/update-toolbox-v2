package organization

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// ensureNoCascadingRows replaces the broad cascade rejection with a stricter
// row-level proof: no implicit child mutation is permitted. The configured
// V1 parent-before-child order must have removed approved children explicitly
// before deleting the parent. Shared, unchanged or unapproved children block
// deletion. Foreign key checks remain enabled for the entire transaction.
func ensureNoCascadingRows(ctx context.Context, tx *sql.Tx, rule Rule, id uint64) error {
	const query = `SELECT k.CONSTRAINT_SCHEMA,k.TABLE_NAME,k.CONSTRAINT_NAME,k.COLUMN_NAME,k.REFERENCED_COLUMN_NAME
FROM information_schema.KEY_COLUMN_USAGE k
JOIN information_schema.REFERENTIAL_CONSTRAINTS r
ON k.CONSTRAINT_SCHEMA=r.CONSTRAINT_SCHEMA AND k.TABLE_NAME=r.TABLE_NAME AND k.CONSTRAINT_NAME=r.CONSTRAINT_NAME
WHERE k.REFERENCED_TABLE_SCHEMA=DATABASE() AND k.REFERENCED_TABLE_NAME=?
AND r.DELETE_RULE NOT IN ('RESTRICT','NO ACTION')
ORDER BY k.CONSTRAINT_SCHEMA,k.TABLE_NAME,k.CONSTRAINT_NAME,k.ORDINAL_POSITION`
	rows, err := tx.QueryContext(ctx, query, rule.Table)
	if err != nil {
		return err
	}
	type relation struct {
		schema, table, name string
		child, parent       []string
	}
	var relations []relation
	for rows.Next() {
		var schema, table, name, child, parent string
		if err := rows.Scan(&schema, &table, &name, &child, &parent); err != nil {
			rows.Close()
			return err
		}
		if len(relations) == 0 || relations[len(relations)-1].schema != schema || relations[len(relations)-1].table != table || relations[len(relations)-1].name != name {
			relations = append(relations, relation{schema: schema, table: table, name: name})
		}
		last := &relations[len(relations)-1]
		last.child = append(last.child, child)
		last.parent = append(last.parent, parent)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return err
	}
	for _, fk := range relations {
		var local bool
		if err := tx.QueryRowContext(ctx, "SELECT DATABASE()=?", fk.schema).Scan(&local); err != nil {
			return err
		}
		if !local {
			return fmt.Errorf("cross-schema cascade blocks restore of %s", rule.Table)
		}
		columns := make([]string, len(fk.parent))
		join := make([]string, len(fk.parent))
		for i, col := range fk.parent {
			columns[i] = quote(col)
			join[i] = "child." + quote(fk.child[i]) + "=parent." + quote(col)
		}
		// In the serializable write transaction, the locking read also
		// prevents a concurrent insert from creating a new matching child.
		// If a writer races with the FK check, a deadlock or lock timeout
		// aborts the restore. Deployment still requires writer fencing.
		q := "SELECT 1 FROM " + quote(fk.table) + " AS child JOIN (SELECT " + strings.Join(columns, ",") + " FROM " + quote(rule.Table) + " WHERE " + rule.Predicate + ") AS parent ON " + strings.Join(join, " AND ") + " LIMIT 1 FOR UPDATE"
		var exists int
		err := tx.QueryRowContext(ctx, q, argsFor(rule, id)...).Scan(&exists)
		if err == nil {
			return fmt.Errorf("restore of %s would implicitly mutate %s through %s", rule.Table, fk.table, fk.name)
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("verify cascade for %s: %w", rule.Table, err)
		}
	}
	return nil
}
