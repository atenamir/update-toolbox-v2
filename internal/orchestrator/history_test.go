package orchestrator

import (
	"os"
	"path/filepath"
	"testing"
)

func TestArchiveSucceededPreservesOperationHistory(t *testing.T) {
	journal := newLabJournal(t)
	lock, err := journal.Acquire()
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Release()
	manager, err := NewStateManager(testExecutionPlan())
	if err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= len(manager.Snapshot().Steps); i++ {
		if err := manager.StartStep(i); err != nil {
			t.Fatal(err)
		}
		if err := manager.SucceedStep(i); err != nil {
			t.Fatal(err)
		}
	}
	id, err := NewOperationID()
	if err != nil {
		t.Fatal(err)
	}
	if err := journal.Save(lock, id, manager.Snapshot()); err != nil {
		t.Fatal(err)
	}
	if err := journal.ArchiveSucceeded(lock); err != nil {
		t.Fatal(err)
	}
	if _, _, err := journal.Load(); !os.IsNotExist(err) {
		t.Fatalf("current journal still present: %v", err)
	}
	history, err := journal.LoadHistory(id)
	if err != nil {
		t.Fatal(err)
	}
	if history.Status != ExecutionSucceeded {
		t.Fatalf("unexpected archived state %s", history.Status)
	}
	if err := journal.ArchiveSucceeded(lock); !os.IsNotExist(err) {
		t.Fatalf("archive unexpectedly repeats: %v", err)
	}
}

func TestArchiveRejectsUnresolvedOperation(t *testing.T) {
	journal := newLabJournal(t)
	lock, err := journal.Acquire()
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Release()
	manager, err := NewStateManager(testExecutionPlan())
	if err != nil {
		t.Fatal(err)
	}
	id, err := NewOperationID()
	if err != nil {
		t.Fatal(err)
	}
	if err := journal.Save(lock, id, manager.Snapshot()); err != nil {
		t.Fatal(err)
	}
	if err := journal.ArchiveSucceeded(lock); err == nil {
		t.Fatal("pending journal archived")
	}
	if _, err := os.Stat(filepath.Join(journal.dir, "state.json")); err != nil {
		t.Fatal("pending journal was removed")
	}
}

func TestArchiveRequiresHeldLock(t *testing.T) {
	journal := newLabJournal(t)
	if err := journal.ArchiveSucceeded(nil); err == nil {
		t.Fatal("nil lock accepted")
	}
	lock, err := journal.Acquire()
	if err != nil {
		t.Fatal(err)
	}
	if err := lock.Release(); err != nil {
		t.Fatal(err)
	}
	if err := journal.ArchiveSucceeded(lock); err == nil {
		t.Fatal("released lock accepted")
	}
}

func TestLoadHistoryRejectsTraversalAndCorruption(t *testing.T) {
	journal := newLabJournal(t)
	if _, err := journal.LoadHistory("../x"); err == nil {
		t.Fatal("traversal ID accepted")
	}
	dir := filepath.Join(journal.dir, "history")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "historical123.json"), []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := journal.LoadHistory("historical123"); err == nil {
		t.Fatal("corrupt history accepted")
	}
}
