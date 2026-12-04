package patch

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/atenamir/update-toolbox-v2/internal/runtimeconfig"
)

func TestCancelledGeneratorsDoNotPublish(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	out := filepath.Join(t.TempDir(), "patch.tar.gz")
	if _, err := CreatePatchContext(ctx, "unused", "unused", out); !errors.Is(err, context.Canceled) {
		t.Fatalf("unexpected error %v", err)
	}
	if err := BuildMultiComponentPackageWithConfigContext(ctx, nil, nil, out, runtimeconfig.Default()); !errors.Is(err, context.Canceled) {
		t.Fatalf("unexpected bundle error %v", err)
	}
	if _, err := os.Stat(out); !os.IsNotExist(err) {
		t.Fatal("canceled artifact published")
	}
}

func TestGitOutputLimitCannotBeBypassedByCopy(t *testing.T) {
	b := boundedGitOutput{limit: 8}
	_, err := io.Copy(&b, io.LimitReader(strings.NewReader("0123456789"), 10))
	if err == nil || b.buffer.Len() > 8 {
		t.Fatalf("unbounded Git output %d %v", b.buffer.Len(), err)
	}
}
