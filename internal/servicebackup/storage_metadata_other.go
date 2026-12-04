//go:build !linux

package servicebackup

import "os"

func storageOwner(os.FileInfo) (*uint32, *uint32) { return nil, nil }
