package orchestrator

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestClearStaleLockRejectsLiveOwnerAndWrongID(t *testing.T) {
	j := newLabJournal(t)
	lock, err := j.Acquire()
	if err != nil {
		t.Fatal(err)
	}
	manager, err := NewStateManager(testExecutionPlan())
	if err != nil {
		t.Fatal(err)
	}
	id, err := NewOperationID()
	if err != nil {
		t.Fatal(err)
	}
	if err := j.Save(lock, id, manager.Snapshot()); err != nil {
		t.Fatal(err)
	}
	if err := j.ClearStaleLock(id); err == nil {
		t.Fatal("live owner cleared")
	}
	if err := lock.Release(); err != nil {
		t.Fatal(err)
	}
	// Simulate a previous boot; no live process is authorized to own this lock.
	data, err := json.Marshal(lockOwner{PID: os.Getpid(), BootID: "previous-boot-fixture", StartTime: "1"})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(j.dir, "operation.lock")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := j.ClearStaleLock("wrong-operation"); err == nil {
		t.Fatal("wrong ID cleared")
	}
	if err := j.ClearStaleLock(id); err != nil {
		t.Fatal(err)
	}
	if _, _, err := j.Load(); err != nil {
		t.Fatalf("journal lost: %v", err)
	}
	next, err := j.Acquire()
	if err != nil {
		t.Fatal(err)
	}
	if err := next.Release(); err != nil {
		t.Fatal(err)
	}
}

func TestClearStaleLockRefusesLegacyMetadata(t *testing.T) {
	j := newLabJournal(t)
	path := filepath.Join(j.dir, "operation.lock")
	if err := os.WriteFile(path, []byte("legacy"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := j.ClearStaleLock("valid-operation"); err == nil {
		t.Fatal("unknown owner accepted")
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatal(err)
	}
}

func TestClearOrphanedLockRequiresDeadOwnerAndAbsentJournal(t *testing.T) {
	j := newLabJournal(t)
	lock, err := j.Acquire()
	if err != nil {
		t.Fatal(err)
	}
	if err := j.ClearOrphanedLock(); err == nil {
		t.Fatal("live owner cleared without journal")
	}
	if err := lock.Release(); err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(lockOwner{PID: os.Getpid(), BootID: "previous-boot-fixture", StartTime: "1"})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(j.dir, "operation.lock")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	state := filepath.Join(j.dir, "state.json")
	if err := os.WriteFile(state, []byte("corrupt"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := j.ClearOrphanedLock(); err == nil {
		t.Fatal("corrupt journal treated as absent")
	}
	if err := os.Remove(state); err != nil {
		t.Fatal(err)
	}
	if err := j.ClearOrphanedLock(); err != nil {
		t.Fatal(err)
	}
	next, err := j.Acquire()
	if err != nil {
		t.Fatal(err)
	}
	if err := next.Release(); err != nil {
		t.Fatal(err)
	}
}
