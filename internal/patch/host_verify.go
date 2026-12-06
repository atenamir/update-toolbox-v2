package patch

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// VerifyInstallationTransition checks source or target bytes against the exact
// authenticated component archive, without changing the installed tree.
// The caller must fence writers and provide a private archive.
func VerifyInstallationTransition(ctx context.Context, archive, digest, installDir string, extra []string, target bool) error {
	if ctx == nil || !filepath.IsAbs(installDir) || filepath.Clean(installDir) != installDir || installDir == "/" {
		return errors.New("absolute dedicated installation root required")
	}
	resolved, err := filepath.EvalSymlinks(installDir)
	if err != nil || resolved != installDir {
		return errors.New("installation root contains symlink or is unavailable")
	}
	actual, err := HashBundleSnapshot(ctx, archive)
	if err != nil {
		return err
	}
	if actual != digest {
		return errors.New("component archive identity changed")
	}
	m, err := ReadVerifiedPatchManifestContext(ctx, archive)
	if err != nil {
		return err
	}
	if m.FormatVersion != 2 {
		return errors.New("source-bound manifest required")
	}
	if err := ValidateProtectedManifest(m, extra); err != nil {
		return err
	}
	root, err := os.OpenRoot(installDir)
	if err != nil {
		return err
	}
	defer root.Close()
	// Reject links in every existing affected ancestor, including modified
	// files (os.Root alone permits links within its root).
	for _, f := range m.Files {
		if err := ctx.Err(); err != nil {
			return err
		}
		parts := strings.Split(f.Path, "/")
		for i := 1; i <= len(parts); i++ {
			p := filepath.FromSlash(strings.Join(parts[:i], "/"))
			info, err := root.Lstat(p)
			if os.IsNotExist(err) {
				break
			}
			if err != nil {
				return err
			}
			if info.Mode()&os.ModeSymlink != 0 {
				return fmt.Errorf("symlink in affected installation path %q", p)
			}
			if !info.IsDir() {
				break
			}
		}
	}
	if !target {
		return checkApplyTargets(root, m)
	}
	// Reverse the path transition check to prove that additions now exist,
	// deleted paths are absent (or legitimately became directories), and
	// no untracked leaf would be removed by a reverse transition.
	if _, err := planPathTransitions(root, m.Files, true); err != nil {
		return err
	}
	for _, f := range m.Files {
		if err := ctx.Err(); err != nil {
			return err
		}
		if f.Status == "D" {
			continue
		}
		name := filepath.FromSlash(f.Path)
		info, err := root.Lstat(name)
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("expected installed target file %q", f.Path)
		}
		f.SourceSHA256 = f.SHA256
		f.SourceMode = f.Mode
		if err := checkSourceIdentity(root, name, info, f); err != nil {
			return err
		}
	}
	if m.Composer != nil {
		return verifyComposerTree(root, m.Composer.TargetTreeSHA256)
	}
	return nil
}
