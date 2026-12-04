//go:build !linux

package runtimeconfig

// Non-Linux artifact commands are lab/build tools. Linux deployment is the
// supported execution target; this platform has no capacity admission check.
func CheckCopySpace(string, uint64) error { return nil }
