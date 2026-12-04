//go:build !linux

package workflow

import "os/exec"

func configureProcess(_ *exec.Cmd) {}
