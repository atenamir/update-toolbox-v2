//go:build !linux

package selfupdate

import (
	"context"
	"errors"
)

type Receipt struct {
	From                  string `json:"from"`
	To                    string `json:"to"`
	PreviousSHA256        string `json:"previous_sha256"`
	NewSHA256             string `json:"new_sha256"`
	VersionFile           string `json:"version_file,omitempty"`
	PreviousVersion       []byte `json:"previous_version,omitempty"`
	PreviousVersionSHA256 string `json:"previous_version_sha256,omitempty"`
	NewVersionSHA256      string `json:"new_version_sha256,omitempty"`
	VersionMode           uint32 `json:"version_mode,omitempty"`
	VersionUID            int    `json:"version_uid,omitempty"`
	VersionGID            int    `json:"version_gid,omitempty"`
}

func Install(context.Context, string, string, string, string, Release, []byte) (Receipt, error) {
	return Receipt{}, errors.New("self-update requires Linux")
}
func InstallWithVersion(context.Context, string, string, string, string, string, Release, []byte) (Receipt, error) {
	return Receipt{}, errors.New("self-update requires Linux")
}
func Rollback(context.Context, string) error { return errors.New("self-update requires Linux") }
func Finalize(context.Context, string) error { return errors.New("self-update requires Linux") }
func VerifyInstalled(context.Context, string, string) error {
	return errors.New("self-update requires Linux")
}
