//go:build linux

package selfupdate

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"
)

type Receipt struct {
	From           string `json:"from"`
	To             string `json:"to"`
	PreviousSHA256 string `json:"previous_sha256"`
	NewSHA256      string `json:"new_sha256"`
}

func regular(path string) (*os.File, os.FileInfo, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, nil, errors.New("regular file required")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, nil, err
	}
	opened, err := f.Stat()
	if err != nil || !os.SameFile(info, opened) {
		_ = f.Close()
		return nil, nil, errors.New("file identity changed")
	}
	return f, opened, nil
}

func hashCopy(ctx context.Context, w io.Writer, f *os.File) (string, error) {
	h := sha256.New()
	buf := make([]byte, 128<<10)
	var size int64
	for {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		n, err := f.Read(buf)
		size += int64(n)
		if size > MaxBinarySize {
			return "", errors.New("binary exceeds size limit")
		}
		if n > 0 {
			if _, e := io.MultiWriter(w, h).Write(buf[:n]); e != nil {
				return "", e
			}
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", err
		}
	}
	if size == 0 {
		return "", errors.New("empty binary")
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func digest(ctx context.Context, path string) (string, error) {
	f, _, err := regular(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	return hashCopy(ctx, io.Discard, f)
}

func syncDir(path string) error {
	d, err := os.Open(path)
	if err != nil {
		return err
	}
	return errors.Join(d.Sync(), d.Close())
}

// The installation directory must be controlled by the invoking operator.
func trustedTarget(target string) (os.FileInfo, error) {
	if !filepath.IsAbs(target) || filepath.Clean(target) != target {
		return nil, errors.New("absolute clean binary path required")
	}
	parent := filepath.Dir(target)
	resolved, err := filepath.EvalSymlinks(parent)
	if err != nil || resolved != parent {
		return nil, errors.New("installation directory must not contain symlinks")
	}
	dir, err := os.Stat(parent)
	if err != nil {
		return nil, err
	}
	if dir.Mode().Perm()&0022 != 0 || int(dir.Sys().(*syscall.Stat_t).Uid) != os.Geteuid() {
		return nil, errors.New("installation directory must be operator-owned and not group/world writable")
	}
	f, info, err := regular(target)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if info.Mode().Perm()&0022 != 0 || info.Mode().Perm()&0100 == 0 ||
		info.Mode()&(os.ModeSetuid|os.ModeSetgid|os.ModeSticky) != 0 ||
		int(info.Sys().(*syscall.Stat_t).Uid) != os.Geteuid() {
		return nil, errors.New("unsafe installed binary metadata")
	}
	return info, nil
}

func probeVersion(ctx context.Context, binary, want string) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, binary, "version")
	var out boundedOutput
	cmd.Stdout = &out
	cmd.Stderr = io.Discard
	cmd.WaitDelay = 2 * time.Second
	if err := cmd.Run(); err != nil || out.overflow {
		return errors.New("candidate version probe failed")
	}
	for _, line := range strings.Split(out.buf.String(), "\n") {
		if strings.TrimSpace(line) == "Version: "+want {
			return nil
		}
	}
	return errors.New("candidate reports unexpected version")
}

type boundedOutput struct {
	buf      bytes.Buffer
	overflow bool
}

func (b *boundedOutput) Write(p []byte) (int, error) {
	if len(p) > 4096-b.buf.Len() {
		b.overflow = true
		return len(p), nil
	}
	_, _ = b.buf.Write(p)
	return len(p), nil
}

func receiptPath(target string) string  { return target + ".self-update.json" }
func previousPath(target string) string { return target + ".previous" }

func publishReceipt(target string, r Receipt) error {
	f, err := os.CreateTemp(filepath.Dir(target), ".toolbox-receipt-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	err = json.NewEncoder(f).Encode(r)
	if err == nil {
		err = f.Sync()
	}
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	if err := os.Link(f.Name(), receiptPath(target)); err != nil {
		return err
	}
	return syncDir(filepath.Dir(target))
}

func readReceipt(target string) (Receipt, error) {
	var r Receipt
	f, info, err := regular(receiptPath(target))
	if err != nil {
		return r, err
	}
	defer f.Close()
	if info.Mode().Perm()&0077 != 0 || info.Size() > 4096 {
		return r, errors.New("invalid private self-update receipt")
	}
	d := json.NewDecoder(io.LimitReader(f, 4097))
	d.DisallowUnknownFields()
	if err := d.Decode(&r); err != nil {
		return r, err
	}
	var extra any
	if err := d.Decode(&extra); err != io.EOF {
		return r, errors.New("invalid self-update receipt")
	}
	return r, nil
}

// Install verifies an authenticated release and publishes one atomic rename.
// The previous inode and receipt are durable before the rename. If a crash
// occurs, the receipt plus actual digests identify which binary is present.
// No live service is stopped or restarted inside the running server process.
func Install(ctx context.Context, target, candidate, installed, key string, r Release, sig []byte) (Receipt, error) {
	var result Receipt
	if err := Verify(r, installed, runtime.GOOS, runtime.GOARCH, key, sig); err != nil {
		return result, err
	}
	oldInfo, err := trustedTarget(target)
	if err != nil {
		return result, err
	}
	if err := CheckPending(target); err != nil {
		return result, err
	}
	if err := probeVersion(ctx, target, r.From); err != nil {
		return result, err
	}
	oldDigest, err := digest(ctx, target)
	if err != nil {
		return result, err
	}
	source, _, err := regular(candidate)
	if err != nil {
		return result, err
	}
	defer source.Close()
	stage, err := os.CreateTemp(filepath.Dir(target), ".toolbox-candidate-*")
	if err != nil {
		return result, err
	}
	defer os.Remove(stage.Name())
	newDigest, copyErr := hashCopy(ctx, stage, source)
	if copyErr == nil && newDigest != r.SHA256 {
		copyErr = errors.New("candidate SHA256 mismatch")
	}
	if copyErr == nil {
		copyErr = stage.Chown(int(oldInfo.Sys().(*syscall.Stat_t).Uid), int(oldInfo.Sys().(*syscall.Stat_t).Gid))
	}
	if copyErr == nil {
		copyErr = stage.Chmod(oldInfo.Mode().Perm())
	}
	if copyErr == nil {
		copyErr = stage.Sync()
	}
	if err := errors.Join(copyErr, stage.Close()); err != nil {
		return result, err
	}
	if err := probeVersion(ctx, stage.Name(), r.To); err != nil {
		return result, err
	}
	if actual, err := digest(ctx, stage.Name()); err != nil || actual != newDigest {
		return result, errors.New("verified candidate changed after probe")
	}
	now, err := trustedTarget(target)
	if err != nil || !os.SameFile(oldInfo, now) {
		return result, errors.New("installed binary changed during preparation")
	}
	if actual, err := digest(ctx, target); err != nil || actual != oldDigest {
		return result, errors.New("installed binary changed during preparation")
	}
	if err := ctx.Err(); err != nil {
		return result, err
	}
	result = Receipt{From: r.From, To: r.To, PreviousSHA256: oldDigest, NewSHA256: newDigest}
	// Publish a complete receipt before creating the predecessor link.
	// A crash before the link leaves the original binary untouched.
	if err := publishReceipt(target, result); err != nil {
		return result, err
	}
	if err := os.Link(target, previousPath(target)); err != nil {
		return result, err
	}
	if err := syncDir(filepath.Dir(target)); err != nil {
		return result, err
	}
	if err := os.Rename(stage.Name(), target); err != nil {
		return result, err
	}
	if err := syncDir(filepath.Dir(target)); err != nil {
		return result, fmt.Errorf("binary publication requires reconciliation: %w", err)
	}
	return result, nil
}

// Rollback restores only the exact predecessor of the pending installation.
// A crash before publication is also recoverable (the old binary is live).
// A legacy build could crash after linking the old executable but before
// publishing its receipt. Only the exact same inode proves no replacement
// occurred; a separate or corrupt predecessor remains an offline incident.
func legacyUnpublished(target string) error {
	current, err := trustedTarget(target)
	if err != nil {
		return err
	}
	previous, err := os.Lstat(previousPath(target))
	if err != nil || !previous.Mode().IsRegular() || !os.SameFile(current, previous) {
		return errors.New("cannot establish unpublished legacy self-update")
	}
	return nil
}

func Rollback(ctx context.Context, target string) error {
	if _, err := trustedTarget(target); err != nil {
		return err
	}
	r, err := readReceipt(target)
	if errors.Is(err, os.ErrNotExist) {
		return legacyUnpublished(target)
	}
	if err != nil {
		return err
	}
	current, err := digest(ctx, target)
	if err != nil {
		return err
	}
	previous, err := digest(ctx, previousPath(target))
	if errors.Is(err, os.ErrNotExist) && current == r.PreviousSHA256 {
		// Receipt was published but predecessor was not yet linked, or
		// finalization of an already rolled-back binary was interrupted.
		return nil
	}
	if err != nil || previous != r.PreviousSHA256 {
		return errors.New("previous binary missing or corrupt")
	}
	if current == r.NewSHA256 {
		// A temporary hard link keeps the original backup intact until sync.
		tmp, err := os.MkdirTemp(filepath.Dir(target), ".toolbox-rollback-*")
		if err != nil {
			return err
		}
		defer os.RemoveAll(tmp)
		link := filepath.Join(tmp, "binary")
		if err := os.Link(previousPath(target), link); err != nil {
			return err
		}
		if err := os.Rename(link, target); err != nil {
			return err
		}
		if err := syncDir(filepath.Dir(target)); err != nil {
			return err
		}
	} else if current != r.PreviousSHA256 {
		return errors.New("unrecognized installed binary; offline reconciliation required")
	}
	return nil
}

// Finalize removes pending state only after the operator independently
// confirms service health. Keep the prior binary until that confirmation.
func Finalize(ctx context.Context, target string) error {
	if _, err := trustedTarget(target); err != nil {
		return err
	}
	r, err := readReceipt(target)
	if errors.Is(err, os.ErrNotExist) {
		if err := legacyUnpublished(target); err != nil {
			return err
		}
		if err := os.Remove(previousPath(target)); err != nil {
			return err
		}
		return syncDir(filepath.Dir(target))
	}
	if err != nil {
		return err
	}
	current, err := digest(ctx, target)
	if err != nil || (current != r.NewSHA256 && current != r.PreviousSHA256) {
		return errors.New("unrecognized binary; cannot finalize")
	}
	if err := os.Remove(previousPath(target)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := syncDir(filepath.Dir(target)); err != nil {
		return err
	}
	if err := os.Remove(receiptPath(target)); err != nil {
		return err
	}
	return syncDir(filepath.Dir(target))
}
