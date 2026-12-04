package dbbackup

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func nativeFakeClient(t *testing.T, script string) {
	t.Helper()
	if runtime.GOOS != "linux" {
		t.Skip("Linux native dump test")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "mariadb-dump")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+script+"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func TestNativeDumpWorksWithoutDocker(t *testing.T) {
	nativeFakeClient(t, `[ "$1" = "--protocol=socket" ] || exit 21
[ "$2" = "--single-transaction" ] || exit 22
[ "$3" = "--quick" ] || exit 23
[ "$4" = "--routines" ] && [ "$5" = "--events" ] && [ "$6" = "--triggers" ] && [ "$7" = "--add-drop-table" ] || exit 24
[ "$8" = "--user=root" ] && [ "$9" = "--" ] && [ "${10}" = "toolbox_lab" ] || exit 25
[ -z "${MYSQL_PWD:-}" ] || exit 27
printf '%s\n' '-- native sql dump' 'CREATE TABLE restored(id INT);'`)
	t.Setenv("MYSQL_PWD", "secret-from-parent-env")
	result, err := NativeDump(context.Background(), NativeRequest{Database: "toolbox_lab", Username: "root"})
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(result.Directory)
	if err := Verify(result.Directory); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(result.Directory)
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode().Perm()&0077 != 0 {
		t.Fatalf("native backup directory not private: %v", st.Mode())
	}
}

func TestNativeDumpFailsClosedOnClientError(t *testing.T) {
	nativeFakeClient(t, `echo 'fake client refused connection' >&2; exit 42`)
	_, err := NativeDump(context.Background(), NativeRequest{Database: "toolbox_lab", Username: "root"})
	if err == nil || !strings.Contains(err.Error(), "refused") {
		t.Fatalf("expected client error, got %v", err)
	}
}

func TestNativeDumpRejectsEmptyOutput(t *testing.T) {
	nativeFakeClient(t, "exit 0")
	_, err := NativeDump(context.Background(), NativeRequest{Database: "toolbox_lab", Username: "root"})
	if err == nil || !strings.Contains(err.Error(), "empty") {
		t.Fatalf("expected empty dump rejection, got %v", err)
	}
}

func TestNativeDumpRejectsInvalidDatabase(t *testing.T) {
	nativeFakeClient(t, "exit 0")
	_, err := NativeDump(context.Background(), NativeRequest{Database: "toolbox_lab; DROP DATABASE foo", Username: "root"})
	if err == nil {
		t.Fatal("expected invalid database rejection")
	}
}

func TestNativeDumpRequiresContext(t *testing.T) {
	nativeFakeClient(t, "exit 0")
	_, err := NativeDump(nil, NativeRequest{Database: "toolbox_lab", Username: "root"})
	if err == nil {
		t.Fatal("expected nil context rejection")
	}
}
