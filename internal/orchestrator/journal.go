package orchestrator

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// Journal holds a persisted *observation* of the in-memory StateManager.
// It does not execute updates, automatically resume steps or imply rollback.
type Journal struct{ dir string }

type journalRecord struct {
	FormatVersion int               `json:"format_version"`
	OperationID   string            `json:"operation_id"`
	SavedAt       time.Time         `json:"saved_at"`
	State         ExecutionSnapshot `json:"state"`
}

const journalMaxBytes int64 = 1 << 20

func OpenJournal(dir string) (*Journal, error) {
	if dir == "" || !filepath.IsAbs(dir) {
		return nil, errors.New("journal directory must be absolute")
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return nil, errors.New("journal must be a real directory")
	}
	// This lab API may contain identifiers and failure messages: refuse an
	// accessible directory, rather than quietly leaking them to other users.
	if runtime.GOOS != "windows" && info.Mode().Perm()&0077 != 0 {
		return nil, errors.New("journal directory must be private (mode 0700)")
	}
	return &Journal{dir: dir}, nil
}

// NewJournalWorkspace creates a private, disposable on-disk journal location.
// For real update execution, choose a dedicated durable volume instead.
func NewJournalWorkspace() (*Journal, error) {
	dir, err := os.MkdirTemp("", "toolbox-journal-lab-*")
	if err != nil {
		return nil, err
	}
	journal, err := OpenJournal(dir)
	if err != nil {
		_ = os.RemoveAll(dir)
		return nil, err
	}
	return journal, nil
}

func validateRecordedState(s ExecutionSnapshot) error {
	if strings.TrimSpace(s.FromVersion) == "" || strings.TrimSpace(s.ToVersion) == "" ||
		s.FromVersion == s.ToVersion || len(s.Steps) == 0 {
		return errors.New("invalid execution snapshot")
	}
	switch s.Status {
	case ExecutionPending, ExecutionRunning, ExecutionSucceeded, ExecutionFailed, ExecutionCancelled:
	default:
		return fmt.Errorf("invalid execution status %q", s.Status)
	}
	running, failed := 0, 0
	for i, step := range s.Steps {
		if step.Step.Number != i+1 || strings.TrimSpace(step.Step.Component) == "" {
			return fmt.Errorf("invalid execution step %d", i+1)
		}
		switch step.Step.Action {
		case ActionPreflight, ActionBackup, ActionApply, ActionVerify, ActionDockerDown:
		default:
			return fmt.Errorf("invalid execution action %q", step.Step.Action)
		}
		switch step.Status {
		case StatusPending:
			if step.StartedAt != nil || step.FinishedAt != nil || step.Error != "" {
				return errors.New("invalid pending step metadata")
			}
		case StatusRunning:
			running++
			if step.StartedAt == nil || step.FinishedAt != nil || step.Error != "" {
				return errors.New("invalid running step metadata")
			}
		case StatusSucceeded:
			if step.StartedAt == nil || step.FinishedAt == nil || step.Error != "" {
				return errors.New("invalid success step metadata")
			}
		case StatusFailed:
			failed++
			if step.StartedAt == nil || step.FinishedAt == nil || step.Error == "" {
				return errors.New("invalid failed step metadata")
			}
		default:
			return fmt.Errorf("invalid step status %q", step.Status)
		}
		if i > 0 && step.Status != StatusPending && s.Steps[i-1].Status != StatusSucceeded {
			return errors.New("nonsequential execution snapshot")
		}
	}
	if running > 1 || failed > 1 || running+failed > 1 {
		return errors.New("multiple active or failed steps")
	}
	last := s.Steps[len(s.Steps)-1].Status
	switch s.Status {
	case ExecutionPending:
		if s.Steps[0].Status != StatusPending {
			return errors.New("pending execution already started")
		}
	case ExecutionRunning:
		// Between steps the previous step is succeeded, the next is pending,
		// and there is no currently running step. This is a valid checkpoint.
		if failed != 0 || (running == 0 && (s.Steps[0].Status != StatusSucceeded || last == StatusSucceeded)) {
			return errors.New("invalid running execution")
		}
	case ExecutionCancelled:
		if running != 0 || failed != 0 || last == StatusSucceeded {
			return errors.New("invalid cancelled execution")
		}
	case ExecutionFailed:
		if failed != 1 {
			return errors.New("failed execution missing failed step")
		}
	case ExecutionSucceeded:
		if last != StatusSucceeded {
			return errors.New("succeeded execution missing final success")
		}
	}
	return nil
}

// Save writes a complete snapshot atomically by writing a private temporary
// file, syncing it, and renaming it over the previous record.
// Caller must provide this Journal's active exclusive lock.
// On Windows directory fsync is unavailable; see deployment documentation.
func (j *Journal) Save(lock *OperationLock, operationID string, state ExecutionSnapshot) error {
	if j == nil {
		return errors.New("journal required")
	}
	if lock == nil {
		return errors.New("active operation lock required")
	}
	lock.mu.Lock()
	defer lock.mu.Unlock()
	if lock.released || lock.file == nil || lock.path != filepath.Join(j.dir, "operation.lock") {
		return errors.New("journal requires its own active operation lock")
	}
	held, err := lock.file.Stat()
	if err != nil {
		return err
	}
	pathInfo, err := os.Lstat(lock.path)
	if err != nil {
		return err
	}
	if !pathInfo.Mode().IsRegular() || !os.SameFile(held, pathInfo) {
		return errors.New("operation lock replaced or invalid")
	}
	if !validOperationID(operationID) {
		return errors.New("invalid operation ID")
	}
	if err := validateRecordedState(state); err != nil {
		return err
	}
	record := journalRecord{FormatVersion: 1, OperationID: operationID, SavedAt: time.Now().UTC(), State: state}
	data, err := json.MarshalIndent(record, "", "  ")
	if err != nil {
		return err
	}
	if int64(len(data)) > journalMaxBytes {
		return errors.New("execution journal too large")
	}
	// Only the owner of the journal directory can modify these files.
	tmp, err := os.CreateTemp(j.dir, ".state-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if err := tmp.Chmod(0600); err != nil {
		_ = tmp.Close()
		return err
	}
	_, writeErr := tmp.Write(append(data, '\n'))
	if writeErr == nil {
		writeErr = tmp.Sync()
	}
	closeErr := tmp.Close()
	if writeErr != nil {
		return writeErr
	}
	if closeErr != nil {
		return closeErr
	}
	if err := os.Rename(name, filepath.Join(j.dir, "state.json")); err != nil {
		return err
	}
	if runtime.GOOS != "windows" {
		directory, err := os.Open(j.dir)
		if err != nil {
			return err
		}
		syncErr := directory.Sync()
		closeErr := directory.Close()
		if syncErr != nil {
			return syncErr
		}
		return closeErr
	}
	return nil
}

func validOperationID(s string) bool {
	if len(s) < 8 || len(s) > 128 {
		return false
	}
	for _, r := range s {
		if !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_') {
			return false
		}
	}
	return true
}

func (j *Journal) Load() (string, ExecutionSnapshot, error) {
	var empty ExecutionSnapshot
	if j == nil {
		return "", empty, errors.New("journal required")
	}
	name := filepath.Join(j.dir, "state.json")
	st, err := os.Lstat(name)
	if err != nil {
		return "", empty, err
	}
	if !st.Mode().IsRegular() || st.Size() > journalMaxBytes {
		return "", empty, errors.New("invalid journal file")
	}
	file, err := os.Open(name)
	if err != nil {
		return "", empty, err
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil {
		return "", empty, err
	}
	if !opened.Mode().IsRegular() || !os.SameFile(st, opened) || st.Size() != opened.Size() {
		return "", empty, errors.New("journal changed during open")
	}
	b, err := io.ReadAll(io.LimitReader(file, journalMaxBytes+1))
	if err != nil {
		return "", empty, err
	}
	if int64(len(b)) > journalMaxBytes || int64(len(b)) != opened.Size() {
		return "", empty, errors.New("journal file exceeds limit")
	}
	decoder := json.NewDecoder(bytes.NewReader(b))
	decoder.DisallowUnknownFields()
	var record journalRecord
	if err := decoder.Decode(&record); err != nil {
		return "", empty, err
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		return "", empty, errors.New("journal contains trailing data")
	}
	if record.FormatVersion != 1 || !validOperationID(record.OperationID) || record.SavedAt.IsZero() {
		return "", empty, errors.New("invalid journal metadata")
	}
	if err := validateRecordedState(record.State); err != nil {
		return "", empty, err
	}
	return record.OperationID, record.State, nil
}

// NewOperationID generates an unpredictable identifier for one lab operation.
func NewOperationID() (string, error) {
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(id[:]), nil
}

// ValidOperationID validates a server-generated operation identifier.
func ValidOperationID(id string) bool { return validOperationID(id) }
