//go:build !linux

package cmd

import "os"

func terminalColumns(*os.File) int { return 0 }
