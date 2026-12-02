package application

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/atenamir/update-toolbox-v2/internal/orchestrator"
	"github.com/atenamir/update-toolbox-v2/internal/runtimeconfig"
)

func TestOperationQueriesReadSameDurableJournal(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	cfg := runtimeconfig.Default()
	cfg.StateDir = dir
	if _, err := CurrentOperation(cfg); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing journal should report NotExist: %v", err)
	}
	j, err := orchestrator.OpenJournal(dir)
	if err != nil {
		t.Fatal(err)
	}
	lock, err := j.Acquire()
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Release()
	plan := orchestrator.ExecutionPlan{FromVersion: "v1", ToVersion: "v2", Steps: []orchestrator.Step{
		{Number: 1, Component: "baadbaan", Action: orchestrator.ActionPreflight},
	}}
	manager, err := orchestrator.NewStateManager(plan)
	if err != nil {
		t.Fatal(err)
	}
	id, err := orchestrator.NewOperationID()
	if err != nil {
		t.Fatal(err)
	}
	if err := j.Save(lock, id, manager.Snapshot()); err != nil {
		t.Fatal(err)
	}
	current, err := CurrentOperation(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if current.OperationID != id || current.State.Status != orchestrator.ExecutionPending {
		t.Fatalf("unexpected operation: %+v", current)
	}
	if err := manager.StartStep(1); err != nil {
		t.Fatal(err)
	}
	if err := manager.SucceedStep(1); err != nil {
		t.Fatal(err)
	}
	if err := j.Save(lock, id, manager.Snapshot()); err != nil {
		t.Fatal(err)
	}
	if err := j.ArchiveSucceeded(lock); err != nil {
		t.Fatal(err)
	}
	archived, err := CompletedOperation(cfg, id)
	if err != nil {
		t.Fatal(err)
	}
	if archived.State.Status != orchestrator.ExecutionSucceeded {
		t.Fatal("history did not preserve successful operation")
	}
}
