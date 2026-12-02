package orchestrator

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func newLabJournal(t *testing.T) *Journal {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "private")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	j, err := OpenJournal(dir)
	if err != nil {
		t.Fatal(err)
	}
	return j
}

func TestJournalRoundTripAcrossInstances(t *testing.T) {
	journal := newLabJournal(t)
	lock, err := journal.Acquire()
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Release()
	id, err := NewOperationID()
	if err != nil {
		t.Fatal(err)
	}
	manager, err := NewStateManager(testExecutionPlan())
	if err != nil {
		t.Fatal(err)
	}
	if err := journal.Save(lock, id, manager.Snapshot()); err != nil {
		t.Fatal(err)
	}
	if err := manager.StartStep(1); err != nil {
		t.Fatal(err)
	}
	if err := journal.Save(lock, id, manager.Snapshot()); err != nil {
		t.Fatal(err)
	}
	reopened, err := OpenJournal(journal.dir)
	if err != nil {
		t.Fatal(err)
	}
	actualID, state, err := reopened.Load()
	if err != nil {
		t.Fatal(err)
	}
	if actualID != id || state.Status != ExecutionRunning || state.Steps[0].Status != StatusRunning {
		t.Fatalf("journal lost running operation: %q %+v", actualID, state)
	}
	// An incomplete operation is observed but not automatically resumed.
	if state.Steps[1].Status != StatusPending {
		t.Fatalf("step 2 should remain pending: %+v", state.Steps[1])
	}
}

func TestJournalFailureAndCompletion(t *testing.T) {
	for _, testCase := range []struct {
		name    string
		failure bool
	}{{"failure", true}, {"success", false}} {
		t.Run(testCase.name, func(t *testing.T) {
			j := newLabJournal(t)
			lock, err := j.Acquire()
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
			for i := 1; i <= 3; i++ {
				if err := manager.StartStep(i); err != nil {
					t.Fatal(err)
				}
				if testCase.failure && i == 2 {
					if err := manager.FailStep(i, errors.New("lab backup failed")); err != nil {
						t.Fatal(err)
					}
					break
				}
				if err := manager.SucceedStep(i); err != nil {
					t.Fatal(err)
				}
			}
			if err := j.Save(lock, id, manager.Snapshot()); err != nil {
				t.Fatal(err)
			}
			_, stored, err := j.Load()
			if err != nil {
				t.Fatal(err)
			}
			if stored.Status != manager.Snapshot().Status {
				t.Fatal("mismatched final status")
			}
		})
	}
}

func TestJournalRejectsMalformedOrOversizedFiles(t *testing.T) {
	journal := newLabJournal(t)
	for _, content := range []string{"{", "{}", "{\"format_version\":1,\"unknown\":true}"} {
		if err := os.WriteFile(filepath.Join(journal.dir, "state.json"), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
		if _, _, err := journal.Load(); err == nil {
			t.Fatalf("expected invalid journal rejection for %q", content)
		}
	}
	f, err := os.OpenFile(filepath.Join(journal.dir, "state.json"), os.O_TRUNC|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(journalMaxBytes + 1); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if _, _, err := journal.Load(); err == nil {
		t.Fatal("expected oversize rejection")
	}
}

func TestJournalRejectsInvalidSnapshotAndOperationID(t *testing.T) {
	journal := newLabJournal(t)
	manager, err := NewStateManager(testExecutionPlan())
	if err != nil {
		t.Fatal(err)
	}
	lock, err := journal.Acquire()
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Release()
	if err := journal.Save(lock, "../bad", manager.Snapshot()); err == nil {
		t.Fatal("invalid operation ID accepted")
	}
	id, err := NewOperationID()
	if err != nil {
		t.Fatal(err)
	}
	snapshot := manager.Snapshot()
	snapshot.Steps[0].Status = StatusSucceeded
	if err := journal.Save(lock, id, snapshot); err == nil {
		t.Fatal("invalid transition accepted")
	}
	if err := journal.Save(nil, id, manager.Snapshot()); err == nil {
		t.Fatal("missing lock accepted")
	}
}

func TestOperationLockExclusiveAndReusable(t *testing.T) {
	journal := newLabJournal(t)
	first, err := journal.Acquire()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := journal.Acquire(); err == nil || !strings.Contains(err.Error(), "another operation") {
		t.Fatalf("expected exclusive lock refusal: %v", err)
	}
	if err := first.Release(); err != nil {
		t.Fatal(err)
	}
	second, err := journal.Acquire()
	if err != nil {
		t.Fatal(err)
	}
	if err := second.Release(); err != nil {
		t.Fatal(err)
	}
}

func TestOperationLockFailsClosedWithStaleFile(t *testing.T) {
	journal := newLabJournal(t)
	path := filepath.Join(journal.dir, "operation.lock")
	if err := os.WriteFile(path, []byte("stale"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := journal.Acquire(); err == nil {
		t.Fatal("expected stale lock refusal")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "stale" {
		t.Fatal("lock was overwritten")
	}
}

func TestOperationLockRefusesReplacedFile(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows cannot replace an open lock file; covered by exclusive lock test")
	}
	journal := newLabJournal(t)
	lock, err := journal.Acquire()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(lock.path); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(lock.path, []byte("another process"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := lock.Release(); err == nil {
		t.Fatal("expected replaced lock refusal")
	}
	data, err := os.ReadFile(lock.path)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "another process" {
		t.Fatal("removed replacement lock")
	}
	_ = lock.file.Close()
}

func TestOperationLockReleaseRemovesFileAndAllowsReacquire(t *testing.T) {
	j := newLabJournal(t)
	lock, err := j.Acquire()
	if err != nil {
		t.Fatal(err)
	}
	if err := lock.Release(); err != nil {
		t.Fatalf("release lock: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(j.dir, "operation.lock")); !os.IsNotExist(err) {
		t.Fatalf("lock file not removed: %v", err)
	}
	if err := lock.Release(); err == nil {
		t.Fatal("double release should fail")
	}
	next, err := j.Acquire()
	if err != nil {
		t.Fatalf("reacquire lock: %v", err)
	}
	if err := next.Release(); err != nil {
		t.Fatal(err)
	}
}

func TestJournalAcceptsBetweenStepCheckpoint(t *testing.T) {
	j := newLabJournal(t)
	lock, err := j.Acquire()
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Release()
	manager, err := NewStateManager(testExecutionPlan())
	if err != nil {
		t.Fatal(err)
	}
	if err := manager.StartStep(1); err != nil {
		t.Fatal(err)
	}
	if err := manager.SucceedStep(1); err != nil {
		t.Fatal(err)
	}
	id, err := NewOperationID()
	if err != nil {
		t.Fatal(err)
	}
	if err := j.Save(lock, id, manager.Snapshot()); err != nil {
		t.Fatalf("save between-step checkpoint: %v", err)
	}
	_, loaded, err := j.Load()
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Steps[0].Status != StatusSucceeded || loaded.Steps[1].Status != StatusPending || loaded.Status != ExecutionRunning {
		t.Fatalf("unexpected checkpoint: %+v", loaded)
	}
}
