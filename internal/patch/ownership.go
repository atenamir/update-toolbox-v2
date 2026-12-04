package patch

import (
	"fmt"
	"os"
)

type fileOwnership struct {
	UID uint32 `json:"uid"`
	GID uint32 `json:"gid"`
}

func (o *fileOwnership) validate() error {
	if o != nil && (o.UID == ^uint32(0) || o.GID == ^uint32(0)) {
		return fmt.Errorf("invalid filesystem ownership")
	}
	return nil
}

// applyOwnership operates only on the already opened file in a private
// installation copy. Archive metadata never supplies UID or GID.
func applyOwnership(file *os.File, expected *fileOwnership) error {
	if expected == nil {
		return nil
	}
	if err := expected.validate(); err != nil {
		return err
	}
	info, err := file.Stat()
	if err != nil {
		return err
	}
	current := readOwnership(info)
	if current == nil {
		return fmt.Errorf("ownership restoration unsupported on this host")
	}
	if *current == *expected {
		return nil
	}
	return file.Chown(int(expected.UID), int(expected.GID))
}
