package application

import (
	"context"
	"errors"
	"testing"

	"github.com/atenamir/update-toolbox-v2/internal/orchestrator"
)

func TestLabBackupRequiresFreshAdapter(t *testing.T) {
	runner := labRunner{}
	if err := runner.RunStep(context.Background(), orchestrator.Step{Action: orchestrator.ActionBackup, Component: "baadbaan"}); err == nil {
		t.Fatal("backup accepted without fresh adapter")
	}
}

func TestLabBackupPropagatesAdapterFailure(t *testing.T) {
	want := errors.New("dump failed")
	runner := labRunner{createBackup: func(_ context.Context, component string) (string, error) {
		if component != "baadbaan" {
			t.Fatalf("unexpected component %q", component)
		}
		return "", want
	}}
	if err := runner.RunStep(context.Background(), orchestrator.Step{Action: orchestrator.ActionBackup, Component: "baadbaan"}); !errors.Is(err, want) {
		t.Fatalf("expected backup failure, got %v", err)
	}
}
