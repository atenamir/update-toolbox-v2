package orchestrator

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

type lockOwner struct {
	PID                     int    `json:"pid"`
	BootID                  string `json:"boot_id"`
	StartTime               string `json:"start_time"`
	PIDNamespace            string `json:"pid_namespace,omitempty"`
	OrganizationOperationID string `json:"organization_operation_id,omitempty"`
}

func bootID() (string, error) {
	data, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	return strings.TrimSpace(string(data)), err
}

func processStart(pid int) (string, error) {
	if pid <= 0 {
		return "", errors.New("invalid process identifier")
	}
	data, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "stat"))
	if err != nil {
		return "", err
	}
	// The command name may contain spaces and parentheses.
	end := strings.LastIndexByte(string(data), ')')
	if end < 0 {
		return "", errors.New("invalid process identity")
	}
	fields := strings.Fields(string(data[end+1:]))
	if len(fields) <= 19 {
		return "", errors.New("incomplete process identity")
	}
	return fields[19], nil
}

func recordLockOwner(file *os.File, organizationID string) error {
	// Hold the kernel lock for the entire operation, not just during stale
	// clearance. This prevents a second PID namespace from bypassing a live owner.
	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return err
	}
	namespace, err := os.Readlink("/proc/self/ns/pid")
	if err != nil {
		return err
	}
	boot, err := bootID()
	if err != nil {
		return err
	}
	start, err := processStart(os.Getpid())
	if err != nil {
		return err
	}
	return json.NewEncoder(file).Encode(lockOwner{PID: os.Getpid(), BootID: boot, StartTime: start, PIDNamespace: namespace, OrganizationOperationID: organizationID})
}

func readLockOwner(file *os.File) (lockOwner, error) {
	var owner lockOwner
	data, err := io.ReadAll(io.LimitReader(file, 4097))
	if err != nil {
		return owner, err
	}
	if len(data) > 4096 {
		return owner, errors.New("oversized lock metadata")
	}
	if err := json.Unmarshal(data, &owner); err != nil {
		return owner, err
	}
	if owner.PID <= 0 || owner.BootID == "" || owner.StartTime == "" ||
		(owner.OrganizationOperationID != "" && !validOperationID(owner.OrganizationOperationID)) {
		return owner, errors.New("unverifiable lock owner")
	}
	return owner, nil
}

// ClearStaleLock is an explicit offline recovery operation. The caller must
// independently ensure all external commands and remote mutations have stopped.
// Legacy locks lacking owner metadata are intentionally not cleared.
func (j *Journal) ClearStaleLock(expectedID string) error {
	if !validOperationID(expectedID) {
		return errors.New("exact operation ID required")
	}
	return j.clearDeadLock(expectedID, false)
}

// ClearOrphanedLock handles a crash before journal publication. It refuses
// any existing or unreadable journal and still requires a dead verified owner.
func (j *Journal) ClearOrphanedLock() error {
	return j.clearDeadLock("", true)
}

func (j *Journal) clearDeadLock(expectedID string, orphan bool) error {
	if j == nil {
		return errors.New("journal required")
	}
	path := filepath.Join(j.dir, "operation.lock")
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 {
		return errors.New("invalid lock file")
	}
	// Serialize competing recovery attempts on the existing inode, never
	// remove a newly created replacement lock.
	file, err := os.OpenFile(path, os.O_RDWR|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return err
	}
	defer file.Close()
	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return fmt.Errorf("another recovery attempt holds the lock: %w", err)
	}
	opened, err := file.Stat()
	if err != nil {
		return err
	}
	if !os.SameFile(info, opened) {
		return errors.New("lock changed during open")
	}
	owner, err := readLockOwner(file)
	if err != nil {
		return fmt.Errorf("cannot safely identify stale owner: %w", err)
	}
	boot, err := bootID()
	if err != nil {
		return err
	}
	if owner.BootID == boot {
		namespace, err := os.Readlink("/proc/self/ns/pid")
		if err != nil || owner.PIDNamespace == "" || namespace != owner.PIDNamespace {
			return errors.New("cannot establish owner death across PID namespaces or legacy lock metadata")
		}
		start, err := processStart(owner.PID)
		if err == nil && start == owner.StartTime {
			return errors.New("lock owner is still present; refusing recovery")
		}
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("cannot establish lock owner death: %w", err)
		}
	}
	if owner.OrganizationOperationID != "" {
		if orphan || expectedID != owner.OrganizationOperationID {
			return errors.New("exact organization operation ID must match the stale lock owner")
		}
		// An unrelated successful full update may still be the current journal.
		// An unresolved or corrupt full update must never be bypassed.
		if _, state, err := j.Load(); err == nil {
			if state.Status != ExecutionSucceeded {
				return errors.New("unresolved full update blocks organization lock recovery")
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
	} else if orphan {
		// Check the pathname itself; Load errors caused by malformed or
		// inaccessible state must never be treated as absence.
		if _, err := os.Lstat(filepath.Join(j.dir, "state.json")); !errors.Is(err, os.ErrNotExist) {
			return errors.New("orphaned lock clearance requires absent journal")
		}
	} else {
		id, _, err := j.Load()
		if err != nil {
			return err
		}
		if id != expectedID {
			return errors.New("operation ID does not match stale lock journal")
		}
	}
	current, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !os.SameFile(opened, current) {
		return errors.New("lock was replaced during recovery")
	}
	if err := os.Remove(path); err != nil {
		return err
	}
	return syncJournalDirectory(j.dir)
}
