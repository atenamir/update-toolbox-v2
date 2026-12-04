//go:build linux

package updatelog

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
	"time"
)

type File struct {
	path     string
	maxBytes int64
	backups  int
}

func Open(path string, maxBytes int64, backups int) (*File, error) {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path || path == "/" || maxBytes < 4096 || backups < 1 || backups > 30 {
		return nil, errors.New("invalid log configuration")
	}
	l := &File{path: path, maxBytes: maxBytes, backups: backups}
	if err := l.withLock(func(root *os.Root, name string) error {
		f, err := openRegular(root, name, syscall.O_WRONLY|syscall.O_APPEND|syscall.O_CREAT)
		if err != nil {
			return err
		}
		return f.Close()
	}); err != nil {
		return nil, err
	}
	return l, nil
}

// Reopen on every record: concurrent CLI/API processes and log rotation
// always append to the current inode. The lock is distinct from the log.
func (l *File) withLock(fn func(*os.Root, string) error) error {
	dir := filepath.Dir(l.path)
	actual, err := filepath.EvalSymlinks(dir)
	if err != nil || actual != dir {
		return errors.New("log directory must exist and not traverse symlinks")
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	info, err := root.Stat(".")
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode().Perm()&0022 != 0 {
		return errors.New("log directory must not be group/world writable")
	}
	name := filepath.Base(l.path)
	lock, err := openRegular(root, name+".lock", syscall.O_RDWR|syscall.O_CREAT)
	if err != nil {
		return err
	}
	defer lock.Close()
	deadline := time.Now().Add(2 * time.Second)
	for {
		err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			break
		}
		if !errors.Is(err, syscall.EINTR) && !errors.Is(err, syscall.EWOULDBLOCK) {
			break
		}
		if !time.Now().Before(deadline) {
			return errors.New("update log lock timeout")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err != nil {
		return err
	}
	defer syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)
	return fn(root, name)
}

func checkRegular(info os.FileInfo) error {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || !info.Mode().IsRegular() || st.Nlink != 1 || st.Uid != uint32(os.Geteuid()) || info.Mode().Perm()&0137 != 0 || info.Mode()&(os.ModeSetuid|os.ModeSetgid|os.ModeSticky) != 0 {
		return errors.New("log file must be owned by Toolbox, regular, unlinked and mode 0600 or 0640")
	}
	return nil
}

func openRegular(root *os.Root, name string, flags int) (*os.File, error) {
	// O_NONBLOCK prevents a hostile FIFO from blocking before fstat.
	f, err := root.OpenFile(name, flags|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0640)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err == nil {
		err = checkRegular(info)
	}
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	return f, nil
}

func (l *File) Append(line string) error {
	data := []byte(clean(line) + "\n")
	if int64(len(data)) > l.maxBytes {
		return errors.New("oversized log record")
	}
	return l.withLock(func(root *os.Root, name string) error {
		f, err := openRegular(root, name, syscall.O_WRONLY|syscall.O_APPEND|syscall.O_CREAT)
		if err != nil {
			return err
		}
		info, err := f.Stat()
		if err != nil {
			_ = f.Close()
			return err
		}
		if info.Size() > 0 && info.Size() > l.maxBytes-int64(len(data)) {
			if err := f.Close(); err != nil {
				return err
			}
			if err := l.rotate(root, name); err != nil {
				return err
			}
			f, err = openRegular(root, name, syscall.O_WRONLY|syscall.O_APPEND|syscall.O_CREAT)
			if err != nil {
				return err
			}
		}
		n, err := f.Write(data)
		if err == nil && n != len(data) {
			err = errors.New("short log write")
		}
		return errors.Join(err, f.Close())
	})
}

func (l *File) rotate(root *os.Root, name string) error {
	// Refuse unrelated files, symlinks and hardlinks before rotating.
	exists := make([]bool, l.backups+1)
	exists[0] = true
	for i := 1; i <= l.backups; i++ {
		info, err := root.Lstat(name + "." + strconv.Itoa(i))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		if err := checkRegular(info); err != nil {
			return fmt.Errorf("unsafe rotated log: %w", err)
		}
		exists[i] = true
	}
	if exists[l.backups] {
		if err := root.Remove(name + "." + strconv.Itoa(l.backups)); err != nil {
			return err
		}
	}
	for i := l.backups - 1; i >= 0; i-- {
		if !exists[i] {
			continue
		}
		source := name
		if i > 0 {
			source += "." + strconv.Itoa(i)
		}
		if err := root.Rename(source, name+"."+strconv.Itoa(i+1)); err != nil {
			return err
		}
	}
	return nil
}
