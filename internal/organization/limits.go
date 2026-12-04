package organization

import (
	"context"
	"fmt"
)

// Limits bound in-memory tenant snapshots. Defaults preserve the existing
// safety boundary; operators can opt into larger snapshots after RAM review.
type Limits struct{ Bytes, Rows int }
type limitsKey struct{}

func WithLimits(ctx context.Context, bytes, rows int) (context.Context, error) {
	if bytes == 0 {
		bytes = MaxSnapshotBytes
	}
	if rows == 0 {
		rows = maxRows
	}
	if bytes < 1 || bytes > 256<<20 || rows < 1 || rows > 1000000 {
		return nil, fmt.Errorf("invalid organization resource limits")
	}
	return context.WithValue(ctx, limitsKey{}, Limits{bytes, rows}), nil
}
func limits(ctx context.Context) Limits {
	if l, ok := ctx.Value(limitsKey{}).(Limits); ok {
		return l
	}
	return Limits{MaxSnapshotBytes, maxRows}
}
