//go:build !linux

package updatelog

import "errors"

type File struct{}

func Open(string, int64, int) (*File, error) {
	return nil, errors.New("operational log requires Linux")
}
func (*File) Append(string) error { return errors.New("operational log requires Linux") }
