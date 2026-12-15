package orchestrator

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sync"
)

// OperationLock provides exclusive coordination on one trusted journal
// directory using O_EXCL creation. A crash leaves a stale lock: fail closed
// and require operator investigation; NEVER delete a lock automatically.
type OperationLock struct {
	mu       sync.Mutex
	file     *os.File
	path     string
	released bool
}

func (j *Journal) Acquire() (*OperationLock, error) {
	return j.acquire("")
}

// AcquireOrganization binds a tenant operation to the durable lock owner.
// It cannot be confused with the previous full-update journal during recovery.
func (j *Journal) AcquireOrganization(operationID string) (*OperationLock, error) {
	if !ValidOperationID(operationID) {
		return nil, errors.New("exact organization operation ID required")
	}
	if runtime.GOOS != "linux" {
		return nil, errors.New("organization lock recovery requires Linux")
	}
	return j.acquire(operationID)
}

func (j *Journal) acquire(organizationID string) (*OperationLock, error) {
	if j == nil {
		return nil, errors.New("journal required")
	}
	path := filepath.Join(j.dir, "operation.lock")
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if err != nil {
		if errors.Is(err, os.ErrExist) {
			return nil, errors.New("another operation may be active or a stale lock exists; inspect manually")
		}
		return nil, err
	}
	if err := recordLockOwner(file, organizationID); err != nil {
		_ = file.Close()
		_ = os.Remove(path)
		return nil, err
	}
	if err := file.Sync(); err != nil {
		_ = file.Close()
		_ = os.Remove(path)
		return nil, err
	}
	if runtime.GOOS != "windows" {
		directory, err := os.Open(j.dir)
		if err != nil {
			_ = file.Close()
			return nil, err
		}
		syncErr := directory.Sync()
		closeErr := directory.Close()
		if syncErr != nil || closeErr != nil {
			_ = file.Close()
			if syncErr != nil {
				return nil, syncErr
			}
			return nil, closeErr
		}
	}
	return &OperationLock{file: file, path: path}, nil
}

// Release removes only the file still matching this lock's open descriptor.
// A replaced lock is never deleted by this holder.
func (l *OperationLock) Release() error {
	if l == nil {
		return errors.New("lock required")
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.released {
		return errors.New("operation lock already released")
	}
	current, err := os.Lstat(l.path)
	if err != nil {
		return fmt.Errorf("inspect held lock: %w", err)
	}
	opened, err := l.file.Stat()
	if err != nil {
		return err
	}
	if !current.Mode().IsRegular() || !os.SameFile(opened, current) {
		return errors.New("operation lock was replaced; refuse to remove it")
	}
	// Windows does not permit deleting a file still opened without shared
	// delete access. Close the descriptor first after identity validation.
	// Other OSes retain an open descriptor until unlink is complete.
	if runtime.GOOS == "windows" {
		if err := l.file.Close(); err != nil {
			return err
		}
		l.file = nil
		// Recheck identity after close; if replaced, do not delete it.
		current, err = os.Lstat(l.path)
		if err != nil {
			return err
		}
		if !os.SameFile(opened, current) {
			return errors.New("operation lock replaced after close")
		}
		if err := os.Remove(l.path); err != nil {
			return err
		}
		l.released = true
		return nil
	}
	if err := os.Remove(l.path); err != nil {
		return err
	}
	l.released = true
	closeErr := l.file.Close()
	if closeErr != nil {
		return closeErr
	}
	if runtime.GOOS != "windows" {
		directory, err := os.Open(filepath.Dir(l.path))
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

// RetainForRecovery closes the descriptor without unlinking the durable lock.
// A failed journal write can leave an apparently successful but uncommitted
// record. The next invocation must not proceed until offline reconciliation.
func (l *OperationLock) RetainForRecovery() error {
	if l == nil {
		return errors.New("lock required")
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.released || l.file == nil {
		return errors.New("operation lock already released")
	}
	l.released = true
	err := l.file.Close()
	l.file = nil
	return err
}
