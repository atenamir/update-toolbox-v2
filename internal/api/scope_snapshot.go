package api

import (
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/atenamir/update-toolbox-v2/internal/application"
	"github.com/atenamir/update-toolbox-v2/internal/patch"
	"github.com/atenamir/update-toolbox-v2/internal/runtimeconfig"
)

// snapshotPreflightScope consumes only rooted file handles and passes private
// copies to the application. Request paths are never reopened by Preflight.
func snapshotPreflightScope(cfg *runtimeconfig.Config, r application.PreflightRequest) (application.PreflightRequest, func(), error) {
	noop := func() {}
	if cfg == nil {
		return r, noop, nil
	}
	if err := enforcePreflightScope(cfg, r); err != nil {
		return r, noop, err
	}
	dir, err := os.MkdirTemp("", "toolbox-api-input-*")
	if err != nil {
		return r, noop, err
	}
	cleanup := func() { _ = os.RemoveAll(dir) }
	success := false
	defer func() {
		if !success {
			cleanup()
		}
	}()
	root, err := os.OpenRoot(cfg.BundleRoot)
	if err != nil {
		return r, noop, err
	}
	defer root.Close()
	relative, err := filepath.Rel(cfg.BundleRoot, r.BundlePath)
	if err != nil || !filepath.IsLocal(relative) || relative == "." {
		return r, noop, fmt.Errorf("bundle must be inside approved root")
	}
	r.BundlePath = filepath.Join(dir, "bundle.tar.gz")
	if err := copyScopedFile(root, relative, r.BundlePath, 64<<30); err != nil {
		return r, noop, err
	}
	if cfg.BundlePublicKey != "" {
		if err := copyScopedFile(root, relative+".sig", r.BundlePath+".sig", patch.SignatureSize); err != nil {
			return r, noop, fmt.Errorf("required signature unavailable: %w", err)
		}
	}
	versions := make(map[string]string, len(r.VersionFiles))
	for component := range r.VersionFiles {
		approved := cfg.VersionFiles[component]
		parent, err := os.OpenRoot(filepath.Dir(approved))
		if err != nil {
			return r, noop, err
		}
		target := filepath.Join(dir, component+".version")
		copyErr := copyScopedFile(parent, filepath.Base(approved), target, 4096)
		closeErr := parent.Close()
		if copyErr != nil {
			return r, noop, copyErr
		}
		if closeErr != nil {
			return r, noop, closeErr
		}
		versions[component] = target
	}
	r.VersionFiles = versions
	success = true
	return r, cleanup, nil
}

func copyScopedFile(root *os.Root, name, target string, limit int64) error {
	info, err := root.Lstat(name)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() < 1 || info.Size() > limit {
		return fmt.Errorf("invalid scoped input")
	}
	src, err := root.Open(name)
	if err != nil {
		return err
	}
	defer src.Close()
	opened, err := src.Stat()
	if err != nil {
		return err
	}
	if !os.SameFile(info, opened) || !opened.Mode().IsRegular() || opened.Size() != info.Size() {
		return fmt.Errorf("scoped input changed")
	}
	dst, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	n, copyErr := io.Copy(dst, io.LimitReader(src, info.Size()+1))
	closeErr := dst.Close()
	if copyErr != nil {
		return copyErr
	}
	if closeErr != nil {
		return closeErr
	}
	if n != info.Size() {
		return fmt.Errorf("scoped input size changed")
	}
	return nil
}
