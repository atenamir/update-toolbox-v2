//go:build !linux

package orchestrator

import (
	"errors"
	"os"
)

func recordLockOwner(_ *os.File, _ string) error { return nil }

func (j *Journal) ClearStaleLock(_ string) error {
	return errors.New("stale lock owner verification is supported only on Linux")
}

func (j *Journal) ClearOrphanedLock() error {
	return errors.New("orphaned lock owner verification is supported only on Linux")
}
