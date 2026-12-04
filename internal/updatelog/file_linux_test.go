//go:build linux

package updatelog

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

func TestRotationBoundedAndConcurrent(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "updatetoolbox.log")
	a, err := Open(path, 4096, 2)
	if err != nil {
		t.Fatal(err)
	}
	b, err := Open(path, 4096, 2)
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i, logger := range []*File{a, b} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for n := 0; n < 100; n++ {
				if err := logger.Append(fmt.Sprintf("worker=%d index=%d %s", i, n, strings.Repeat("x", 130))); err != nil {
					t.Error(err)
					return
				}
			}
		}()
	}
	wg.Wait()
	for _, suffix := range []string{"", ".1", ".2"} {
		data, err := os.ReadFile(path + suffix)
		if err != nil {
			t.Fatal(err)
		}
		if len(data) > 4096 || !strings.HasSuffix(string(data), "\n") {
			t.Fatal("invalid log boundary")
		}
		for _, line := range strings.Split(strings.TrimSuffix(string(data), "\n"), "\n") {
			if !strings.HasPrefix(line, "worker=") || !strings.HasSuffix(line, strings.Repeat("x", 130)) {
				t.Fatal("interleaved record")
			}
		}
	}
	if _, err := os.Stat(path + ".3"); !os.IsNotExist(err) {
		t.Fatal("retention exceeded")
	}
}

func TestRejectUnsafeLogFiles(t *testing.T) {
	dir := t.TempDir()
	victim := filepath.Join(dir, "victim")
	if err := os.WriteFile(victim, []byte("untouched"), 0600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "updatetoolbox.log")
	if err := os.Symlink(victim, path); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(path, 4096, 2); err == nil {
		t.Fatal("accepted log symlink")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(victim, path); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(path, 4096, 2); err == nil {
		t.Fatal("accepted log hardlink")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	l, err := Open(path, 4096, 2)
	if err != nil {
		t.Fatal(err)
	}
	if err := l.Append(strings.Repeat("x", 4000)); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(victim, path+".1"); err != nil {
		t.Fatal(err)
	}
	if err := l.Append(strings.Repeat("x", 200)); err == nil {
		t.Fatal("accepted rotated symlink")
	}
	if data, err := os.ReadFile(victim); err != nil || string(data) != "untouched" {
		t.Fatal("unrelated file modified")
	}
}

func TestLogLockTimeout(t *testing.T) {
	path := filepath.Join(t.TempDir(), "updatetoolbox.log")
	l, err := Open(path, 4096, 2)
	if err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(path+".lock", os.O_RDWR, 0600)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		t.Fatal(err)
	}
	defer syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
	start := time.Now()
	if err := l.Append("blocked"); err == nil || time.Since(start) > 4*time.Second {
		t.Fatalf("expected bounded lock failure: %v", err)
	}
}
