package application

import (
	"context"
	"testing"

	"github.com/atenamir/update-toolbox-v2/internal/orchestrator"
)

func TestLabVerifyCannotSucceedWithoutValidBackup(t *testing.T) {
	runner := labRunner{backupDir: t.TempDir()}
	if err := runner.RunStep(context.Background(), orchestrator.Step{Action: orchestrator.ActionVerify, Component: "baadbaan"}); err == nil {
		t.Fatal("verification accepted missing backup")
	}
}
