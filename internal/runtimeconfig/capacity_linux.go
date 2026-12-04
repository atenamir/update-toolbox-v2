//go:build linux

package runtimeconfig

import (
	"fmt"
	"syscall"
)

// CheckCopySpace is an admission check, not a reservation. The operation must
// still handle ENOSPC safely. It protects a small emergency reserve so an
// artifact copy cannot intentionally consume the last available journal space.
func CheckCopySpace(directory string, size uint64) error {
	var stat syscall.Statfs_t
	if err := syscall.Statfs(directory, &stat); err != nil {
		return fmt.Errorf("inspect destination filesystem: %w", err)
	}
	const reserve uint64 = 64 << 20
	block := uint64(stat.Bsize)
	if block == 0 || size > ^uint64(0)-reserve {
		return fmt.Errorf("invalid disk capacity")
	}
	required := size + reserve
	blocks := required / block
	if required%block != 0 {
		blocks++
	}
	if uint64(stat.Bavail) < blocks {
		return fmt.Errorf("insufficient free disk space for artifact and emergency reserve")
	}
	return nil
}
