package organization

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"errors"
	"fmt"
	"sort"
)

func knownKeylessAssetScope(rule Rule) bool {
	switch rule.Table {
	case "request_asset", "mga_outcome_criteria_asset", "mga_outcome_criteria_threat":
		expected, ok := catalog[rule.Table]
		return ok && expected == rule && !rule.Shared
	default:
		return false
	}
}

type outsideFingerprint struct {
	Rows   int
	SHA256 [sha256.Size]byte
}

// fingerprintOutsideScope records only an in-memory multiset digest, not
// other organizations' records on disk. Length framing preserves NULL,
// empty values and duplicates. The serializable restore transaction and
// writer fence keep the ownership predicate stable during the comparison.
func fingerprintOutsideScope(ctx context.Context, tx *sql.Tx, rule Rule, id uint64, table Table) (outsideFingerprint, error) {
	var zero outsideFingerprint
	q := "SELECT " + columns(table) + " FROM " + quote(rule.Table) + " WHERE NOT COALESCE((" + rule.Predicate + "),0)"
	rows, err := tx.QueryContext(ctx, q, argsFor(rule, id)...)
	if err != nil {
		return zero, fmt.Errorf("verify outside-tenant scope of %s: %w", rule.Table, err)
	}
	defer rows.Close()
	var hashes [][sha256.Size]byte
	var total int64
	limit := limits(ctx)
	for rows.Next() {
		values := make([][]byte, len(table.Columns))
		dest := make([]any, len(values))
		for i := range values {
			dest[i] = &values[i]
		}
		if err := rows.Scan(dest...); err != nil {
			return zero, err
		}
		h := sha256.New()
		var frame [9]byte
		for _, value := range values {
			frame[0] = 0
			if value != nil {
				frame[0] = 1
			}
			binary.BigEndian.PutUint64(frame[1:], uint64(len(value)))
			_, _ = h.Write(frame[:])
			_, _ = h.Write(value)
			total += int64(len(value)) + int64(len(frame))
		}
		if len(hashes) >= limit.Rows || total > int64(limit.Bytes) {
			return zero, errors.New("outside-tenant verification exceeds resource limit")
		}
		var digest [sha256.Size]byte
		copy(digest[:], h.Sum(nil))
		hashes = append(hashes, digest)
	}
	if err := rows.Err(); err != nil {
		return zero, err
	}
	sort.Slice(hashes, func(i, j int) bool { return bytes.Compare(hashes[i][:], hashes[j][:]) < 0 })
	h := sha256.New()
	for _, digest := range hashes {
		_, _ = h.Write(digest[:])
	}
	out := outsideFingerprint{Rows: len(hashes)}
	copy(out.SHA256[:], h.Sum(nil))
	return out, nil
}
