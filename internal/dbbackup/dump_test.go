package dbbackup

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func labRequest(t *testing.T, script string) Request {
	t.Helper()
	if runtime.GOOS != "linux" {
		t.Skip("Linux-only MariaDB dump lab")
	}
	dir := t.TempDir()
	docker := filepath.Join(dir, "docker")
	if err := os.WriteFile(docker, []byte("#!/bin/sh\n"+script+"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	compose := filepath.Join(dir, "docker-compose.yaml")
	if err := os.WriteFile(compose, []byte("services: {}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	return Request{ComposeFile: compose, DatabaseService: "baadbaan_db", Host: "baadbaan_db", Port: "3306", Database: "baadbaan", Username: "toolbox", Password: "private-password"}
}

func TestDumpCreatesVerifiedPrivateBackup(t *testing.T) {
	r := labRequest(t, `[ "$MYSQL_PWD" = "private-password" ] || exit 20
[ "$1" = compose ] || exit 21
seen_transaction=0
seen_quick=0
for arg in "$@"; do
  case "$arg" in
    --single-transaction) seen_transaction=1 ;;
    --quick) seen_quick=1 ;;
  esac
done
[ "$seen_transaction" -eq 1 ] && [ "$seen_quick" -eq 1 ] || exit 22
printf '%s\n' '-- MariaDB dump' 'CREATE TABLE dummy(id INT);'`)
	got, err := Dump(context.Background(), r)
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(got.Directory)
	if got.Size <= 0 || len(got.SHA256) != 64 {
		t.Fatalf("invalid result: %+v", got)
	}
	if err := Verify(got.Directory); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(got.Directory)
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode().Perm()&0077 != 0 {
		t.Fatalf("backup directory exposed to other users: %v", st.Mode())
	}
}

func TestDumpRejectsFailedClientAndCleansUp(t *testing.T) {
	r := labRequest(t, `echo 'ERROR 1045: access denied' >&2; exit 1`)
	got, err := Dump(context.Background(), r)
	if err == nil {
		t.Fatal("expected failure")
	}
	if got.Directory != "" {
		t.Fatalf("should not return unusable dump: %+v", got)
	}
	if !strings.Contains(err.Error(), "1045") {
		t.Fatalf("expected diagnostic without secret: %v", err)
	}
}

func TestDumpRedactsPasswordOnError(t *testing.T) {
	r := labRequest(t, `echo 'private-password rejected' >&2; exit 1`)
	_, err := Dump(context.Background(), r)
	if err == nil || strings.Contains(err.Error(), r.Password) {
		t.Fatalf("password leaked: %v", err)
	}
}

func TestDumpRejectsEmptyOutput(t *testing.T) {
	r := labRequest(t, "exit 0")
	_, err := Dump(context.Background(), r)
	if err == nil || !strings.Contains(err.Error(), "empty") {
		t.Fatalf("expected empty dump rejection: %v", err)
	}
}

func TestVerifyDetectsTamperedSQL(t *testing.T) {
	r := labRequest(t, `printf '%s\n' 'CREATE TABLE test(id INT);'`)
	got, err := Dump(context.Background(), r)
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(got.Directory)
	if err := os.WriteFile(got.SQLPath, []byte("corrupted"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := Verify(got.Directory); err == nil {
		t.Fatal("expected corrupted dump rejection")
	}
}

func TestDumpRejectsInvalidServiceBeforeExecution(t *testing.T) {
	r := labRequest(t, `exit 0`)
	r.DatabaseService = "db;rm -rf /"
	if _, err := Dump(context.Background(), r); err == nil {
		t.Fatal("expected invalid service rejection")
	}
}

func TestDumpRequiresContext(t *testing.T) {
	r := labRequest(t, `exit 0`)
	if _, err := Dump(nil, r); err == nil {
		t.Fatal("expected nil context rejection")
	}
}

func TestVerifyRejectsOversizedIntegrityIndex(t *testing.T) {
	r := labRequest(t, `printf '%s\n' 'CREATE TABLE sample(id INT);'`)
	got, err := Dump(context.Background(), r)
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(got.Directory)
	index := filepath.Join(got.Directory, "integrity.json")
	file, err := os.OpenFile(index, os.O_WRONLY|os.O_TRUNC, 0600)
	if err != nil {
		t.Fatal(err)
	}
	if err := file.Truncate(1 << 20); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	if err := Verify(got.Directory); err == nil {
		t.Fatal("oversized integrity metadata accepted")
	}
}

func TestVerifyRejectsSymlinkIntegrityIndex(t *testing.T) {
	r := labRequest(t, `printf '%s\n' 'CREATE TABLE sample(id INT);'`)
	got, err := Dump(context.Background(), r)
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(got.Directory)
	index := filepath.Join(got.Directory, "integrity.json")
	if err := os.Remove(index); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(got.SQLPath, index); err != nil {
		t.Skipf("symlinks unsupported: %v", err)
	}
	if err := Verify(got.Directory); err == nil {
		t.Fatal("symlink integrity index accepted")
	}
}
