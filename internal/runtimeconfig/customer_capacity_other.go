//go:build !linux

package runtimeconfig

import "errors"

func availableBytes(string) (uint64, error) {
	return 0, errors.New("disk capacity discovery requires Linux")
}
