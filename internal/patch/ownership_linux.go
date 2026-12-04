//go:build linux

package patch

import (
	"fmt"
	"os"
	"syscall"
)

func readOwnership(info os.FileInfo) *fileOwnership {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return nil
	}
	return &fileOwnership{UID: st.Uid, GID: st.Gid}
}

// Backups may carry local ownership metadata, unlike release archives.
// Only an operator-owned, private backup directory is accepted by recovery.
func checkBackupOwnership(info os.FileInfo) error {
	owner := readOwnership(info)
	if owner == nil || owner.UID != uint32(os.Geteuid()) || info.Mode().Perm()&0077 != 0 {
		return fmt.Errorf("recovery requires an operator-owned private backup directory")
	}
	return nil
}
