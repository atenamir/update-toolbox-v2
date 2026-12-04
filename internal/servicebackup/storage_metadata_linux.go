//go:build linux

package servicebackup

import (
	"os"
	"syscall"
)

func storageOwner(info os.FileInfo) (*uint32, *uint32) {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return nil, nil
	}
	uid, gid := st.Uid, st.Gid
	return &uid, &gid
}
