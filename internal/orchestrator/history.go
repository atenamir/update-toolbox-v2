package orchestrator

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
)

// ArchiveSucceeded moves a completed execution from state.json to an
// append-only per-operation history. It must run under the same exclusive
// operation lock as Save. Running/failed/pending states never auto-archive.
//
// Hard-linking before unlinking the current journal ensures that a crash
// cannot silently discard the only copy of a completed record. Repeating an
// interrupted archive is safe only when the old record is byte-identical.
func (j *Journal) ArchiveSucceeded(lock *OperationLock) error {
	return j.archive(lock, "", false)
}

// ArchiveReconciled preserves an unresolved execution separately after the
// application has verified compensation and the operator has confirmed health.
func (j *Journal) ArchiveReconciled(lock *OperationLock, expectedID string) error {
	if !validOperationID(expectedID) {
		return errors.New("invalid reconciliation operation ID")
	}
	return j.archive(lock, expectedID, true)
}

func (j *Journal) archive(lock *OperationLock, expectedID string, reconciled bool) error {
	if j == nil || lock == nil {
		return errors.New("journal and lock required")
	}
	lock.mu.Lock()
	defer lock.mu.Unlock()
	if lock.released || lock.file == nil || lock.path != filepath.Join(j.dir, "operation.lock") {
		return errors.New("archive requires its active journal lock")
	}
	held, err := lock.file.Stat()
	if err != nil {
		return err
	}
	current, err := os.Lstat(lock.path)
	if err != nil {
		return err
	}
	if !current.Mode().IsRegular() || !os.SameFile(held, current) {
		return errors.New("operation lock replaced")
	}
	id, state, err := j.Load()
	if err != nil {
		return err
	}
	directory := "history"
	if reconciled {
		if id != expectedID || state.Status == ExecutionSucceeded {
			return errors.New("only the exact unresolved operation may be reconciled")
		}
		directory = "reconciled"
	} else if state.Status != ExecutionSucceeded {
		return fmt.Errorf("operation %q is %s; manual reconciliation required", id, state.Status)
	}
	archiveDir := filepath.Join(j.dir, directory)
	if err := os.MkdirAll(archiveDir, 0700); err != nil {
		return err
	}
	info, err := os.Lstat(archiveDir)
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return errors.New("invalid history directory")
	}
	if runtime.GOOS != "windows" && info.Mode().Perm()&0077 != 0 {
		return errors.New("history directory must be private")
	}
	source := filepath.Join(j.dir, "state.json")
	destination := filepath.Join(archiveDir, id+".json")
	if err := os.Link(source, destination); err != nil {
		if !errors.Is(err, os.ErrExist) {
			return fmt.Errorf("archive successful operation: %w", err)
		}
		original, err := os.ReadFile(source)
		if err != nil {
			return err
		}
		previous, err := os.ReadFile(destination)
		if err != nil {
			return err
		}
		if !bytes.Equal(original, previous) {
			return errors.New("history collision: refuse to overwrite existing record")
		}
	}
	if err := syncJournalDirectory(archiveDir); err != nil {
		return err
	}
	if err := os.Remove(source); err != nil {
		return err
	}
	return syncJournalDirectory(j.dir)
}

func syncJournalDirectory(directory string) error {
	if runtime.GOOS == "windows" {
		return nil
	}
	f, err := os.Open(directory)
	if err != nil {
		return err
	}
	err = f.Sync()
	closeErr := f.Close()
	if err != nil {
		return err
	}
	return closeErr
}

// LoadHistory returns one completed archived snapshot by exact operation ID.
// It never mutates the journal and rejects corrupt, oversized, or untrusted
// paths. Completed history is readable even when a new operation is active.
func (j *Journal) LoadHistory(id string) (ExecutionSnapshot, error) {
	var zero ExecutionSnapshot
	if j == nil || !validOperationID(id) {
		return zero, errors.New("invalid history operation ID")
	}
	filename := filepath.Join(j.dir, "history", id+".json")
	info, err := os.Lstat(filename)
	if err != nil {
		return zero, err
	}
	if !info.Mode().IsRegular() || info.Size() > journalMaxBytes {
		return zero, errors.New("invalid history file")
	}
	file, err := os.Open(filename)
	if err != nil {
		return zero, err
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil {
		return zero, err
	}
	if !opened.Mode().IsRegular() || !os.SameFile(info, opened) {
		return zero, errors.New("history file changed during open")
	}
	data, err := io.ReadAll(io.LimitReader(file, journalMaxBytes+1))
	if err != nil {
		return zero, err
	}
	if int64(len(data)) > journalMaxBytes {
		return zero, errors.New("oversized history")
	}
	var record journalRecord
	if err := json.Unmarshal(data, &record); err != nil {
		return zero, err
	}
	if record.FormatVersion != 1 || record.OperationID != id || record.State.Status != ExecutionSucceeded {
		return zero, errors.New("invalid archived operation")
	}
	if err := validateRecordedState(record.State); err != nil {
		return zero, err
	}
	return record.State, nil
}
