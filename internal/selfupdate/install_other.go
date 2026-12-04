//go:build !linux

package selfupdate

import (
	"context"
	"errors"
)

type Receipt struct {
	From           string `json:"from"`
	To             string `json:"to"`
	PreviousSHA256 string `json:"previous_sha256"`
	NewSHA256      string `json:"new_sha256"`
}

func Install(context.Context, string, string, string, string, Release, []byte) (Receipt, error) {
	return Receipt{}, errors.New("self-update requires Linux")
}
func Rollback(context.Context, string) error { return errors.New("self-update requires Linux") }
func Finalize(context.Context, string) error { return errors.New("self-update requires Linux") }
