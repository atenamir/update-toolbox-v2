package dbbackup

import (
	"context"
	"os"
	"strings"
	"testing"
)

func TestVerifiedImportRefusesWrongDatabaseAndCorruption(t *testing.T) {
	r := labRequest(t, `case "$*" in
*mariadb-dump*) printf '%s\n' 'CREATE TABLE lab(id INT);' ;;
*) exit 99 ;;
esac`)
	dump, err := Dump(context.Background(), r)
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dump.Directory)
	wrong := r
	wrong.Database = "other"
	if err := ImportVerifiedDump(context.Background(), wrong, dump); err == nil || !strings.Contains(err.Error(), "database identity") {
		t.Fatalf("wrong target reached import: %v", err)
	}
	data, err := os.ReadFile(dump.SQLPath)
	if err != nil {
		t.Fatal(err)
	}
	data[0] ^= 1
	if err := os.WriteFile(dump.SQLPath, data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := ImportVerifiedDump(context.Background(), r, dump); err == nil || !strings.Contains(err.Error(), "integrity mismatch") {
		t.Fatalf("corrupted SQL reached import: %v", err)
	}
}
