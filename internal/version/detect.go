package version

import (
	"context"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
)

const defaultMaxVersionFileSize int64 = 4096

// Source detects one installed version.
type Source interface {
	Detect(context.Context) (Value, error)
}

// FileSource reads an installed version from a small regular file.
type FileSource struct {
	Path     string
	Scheme   Scheme
	MaxBytes int64
}

func (source FileSource) Detect(ctx context.Context) (Value, error) {
	if ctx == nil {
		return Value{}, fmt.Errorf("context is required")
	}
	if err := ctx.Err(); err != nil {
		return Value{}, err
	}
	path := strings.TrimSpace(source.Path)
	if path == "" {
		return Value{}, fmt.Errorf("installed version file path is required")
	}
	maxBytes := source.MaxBytes
	if maxBytes == 0 {
		maxBytes = defaultMaxVersionFileSize
	}
	if maxBytes < 1 || maxBytes > 1<<20 {
		return Value{}, fmt.Errorf("invalid installed version file size limit %d", maxBytes)
	}

	info, err := os.Lstat(path)
	if err != nil {
		return Value{}, fmt.Errorf("inspect installed version file %q: %w", path, err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return Value{}, fmt.Errorf("installed version file must not be a symlink: %q", path)
	}
	if !info.Mode().IsRegular() {
		return Value{}, fmt.Errorf("installed version source is not a regular file: %q", path)
	}
	if info.Size() > maxBytes {
		return Value{}, fmt.Errorf("installed version file %q exceeds %d bytes", path, maxBytes)
	}

	file, err := os.Open(path)
	if err != nil {
		return Value{}, fmt.Errorf("open installed version file %q: %w", path, err)
	}
	defer file.Close()

	// Validate the opened object too. A pathname could be replaced
	// between Lstat and Open; checking the handle avoids trusting a
	// different file or a symlink target opened during that interval.
	openedInfo, err := file.Stat()
	if err != nil {
		return Value{}, fmt.Errorf("stat opened version file %q: %w", path, err)
	}
	if !openedInfo.Mode().IsRegular() || !os.SameFile(info, openedInfo) {
		return Value{}, fmt.Errorf("installed version file changed during open: %q", path)
	}
	if openedInfo.Size() > maxBytes {
		return Value{}, fmt.Errorf("installed version file %q exceeds %d bytes", path, maxBytes)
	}

	data, err := io.ReadAll(io.LimitReader(file, maxBytes+1))
	if err != nil {
		return Value{}, fmt.Errorf("read installed version file %q: %w", path, err)
	}
	if int64(len(data)) > maxBytes {
		return Value{}, fmt.Errorf("installed version file %q exceeds %d bytes", path, maxBytes)
	}

	if err := ctx.Err(); err != nil {
		return Value{}, err
	}

	value, err := Parse(string(data), source.Scheme)
	if err != nil {
		return Value{}, fmt.Errorf("parse installed version file %q: %w", path, err)
	}
	return value, nil
}

type Installed struct {
	Platform   Value
	Components map[string]Value
}

// DetectInstalled detects the platform and optional component versions. It is
// deterministic so configuration errors are reported consistently.
func DetectInstalled(ctx context.Context, platform Source, components map[string]Source) (Installed, error) {
	if ctx == nil {
		return Installed{}, fmt.Errorf("context is required")
	}
	if err := ctx.Err(); err != nil {
		return Installed{}, err
	}
	if platform == nil {
		return Installed{}, fmt.Errorf("platform version source is required")
	}
	platformVersion, err := platform.Detect(ctx)
	if err != nil {
		return Installed{}, fmt.Errorf("detect platform version: %w", err)
	}

	result := Installed{Platform: platformVersion, Components: make(map[string]Value, len(components))}
	names := make([]string, 0, len(components))
	for name := range components {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if err := ctx.Err(); err != nil {
			return Installed{}, err
		}
		if strings.TrimSpace(name) == "" || components[name] == nil {
			return Installed{}, fmt.Errorf("invalid component version source %q", name)
		}
		value, err := components[name].Detect(ctx)
		if err != nil {
			return Installed{}, fmt.Errorf("detect component %q version: %w", name, err)
		}
		result.Components[name] = value
	}
	return result, nil
}
