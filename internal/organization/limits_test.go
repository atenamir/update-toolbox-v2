package organization

import (
	"context"
	"testing"
)

func TestConfiguredSnapshotLimits(t *testing.T) {
	ctx, err := WithLimits(context.Background(), 128<<20, 500000)
	if err != nil || limits(ctx).Rows != 500000 || limits(ctx).Bytes != 128<<20 {
		t.Fatal("limits not applied", err)
	}
	if _, err := WithLimits(context.Background(), 257<<20, 1); err == nil {
		t.Fatal("unbounded memory accepted")
	}
}
