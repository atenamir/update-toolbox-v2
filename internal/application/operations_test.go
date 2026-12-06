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

func TestStalePlatformReceiptReconciliation(t *testing.T) {
	cfg := runtimeconfig.Default()
	cfg.StateDir = filepath.Join(t.TempDir(), "state")
	if err := os.Mkdir(cfg.StateDir, 0700); err != nil {
		t.Fatal(err)
	}
	j, err := orchestrator.OpenJournal(cfg.StateDir)
	if err != nil {
		t.Fatal(err)
	}
	lock, err := j.Acquire()
	if err != nil {
		t.Fatal(err)
	}
	id, err := orchestrator.NewOperationID()
	if err != nil {
		t.Fatal(err)
	}
	m, err := orchestrator.NewStateManager(orchestrator.ExecutionPlan{FromVersion: "1", ToVersion: "2", Steps: []orchestrator.Step{{Number: 1, Component: "baadbaan", Action: orchestrator.ActionVerify}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := m.StartStep(1); err != nil {
		t.Fatal(err)
	}
	if err := m.SucceedStep(1); err != nil {
		t.Fatal(err)
	}
	if err := j.Save(lock, id, m.Snapshot()); err != nil {
		t.Fatal(err)
	}
	p := PlatformReceipt{Filename: "release.utbx", OperationID: id, Status: "running"}
	if got := ReconcilePlatformReceipt(cfg, p); got.Status == "succeeded" {
		t.Fatal("active lock ignored")
	}
	if err := lock.Release(); err != nil {
		t.Fatal(err)
	}
	if got := ReconcilePlatformReceipt(cfg, p); got.Status != "succeeded" || got.Progress.Percent != 100 {
		t.Fatalf("stale receipt not reconciled: %+v", got)
	}
	lock, err = j.Acquire()
	if err != nil {
		t.Fatal(err)
	}
	if err := j.ArchiveSucceeded(lock); err != nil {
		t.Fatal(err)
	}
	if got := ReconcilePlatformReceipt(cfg, p); got.Status != "succeeded" {
		t.Fatal("unrelated lock blocked immutable history")
	}
	if err := lock.Release(); err != nil {
		t.Fatal(err)
	}
	p.OperationID = "ffffffffffffffffffffffffffffffff"
	if got := ReconcilePlatformReceipt(cfg, p); got.Status == "succeeded" {
		t.Fatal("wrong journal matched")
	}
}
