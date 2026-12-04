//go:build !linux

package patch

import "os"

func readOwnership(os.FileInfo) *fileOwnership { return nil }

func checkBackupOwnership(os.FileInfo) error { return nil }
