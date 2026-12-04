package selfupdate

import (
	"errors"
	"os"
	"runtime"
)

// CheckPending prevents new mutations while the installed Toolbox binary
// awaits explicit health confirmation or offline rollback.
func CheckPending(target string) error {
	for _, path := range []string{target + ".self-update.json", target + ".previous"} {
		if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
			return errors.New("pending self-update requires offline reconciliation")
		}
	}
	return nil
}

func CheckRunningBinary() error {
	if runtime.GOOS != "linux" {
		return nil
	}
	target, err := os.Executable()
	if err != nil {
		return err
	}
	return CheckPending(target)
}
