package servicebackup

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/atenamir/update-toolbox-v2/internal/dbbackup"
)

func fixture(t *testing.T, service string) (Request, func()) {
	t.Helper()
	workspace := t.TempDir()
	storage := filepath.Join(workspace, "storage", "app")
	if err := os.MkdirAll(filepath.Join(storage, "keep"), 0700); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		"keep/record.txt":    "important",
		"patches/test.patch": "exclude from baadbaan",
		"versions/v1.json":   "exclude from baadbaan",
		"backup/old.tar":     "exclude from baadbaan",
		"support.txt":        "exclude from baadbaan",
		"exp.txt":            "exclude from baadbaan",
	}
	for path, value := range files {
		dest := filepath.Join(storage, filepath.FromSlash(path))
		if err := os.MkdirAll(filepath.Dir(dest), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(dest, []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	dumpDir := filepath.Join(workspace, "dbdump")
	if err := os.Mkdir(dumpDir, 0700); err != nil {
		t.Fatal(err)
	}
	sql := []byte("CREATE TABLE lab(id INT);\nINSERT INTO lab VALUES (1);\n")
	if err := os.WriteFile(filepath.Join(dumpDir, "database.sql"), sql, 0600); err != nil {
		t.Fatal(err)
	}
	hash := sha256.Sum256(sql)
	digest := hex.EncodeToString(hash[:])
	meta := map[string]any{"format_version": 1, "sha256": digest, "size": len(sql)}
	bytes, err := json.Marshal(meta)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dumpDir, "integrity.json"), bytes, 0600); err != nil {
		t.Fatal(err)
	}
	r := Request{Service: service, StorageApp: storage, DatabaseDump: dbbackup.Result{
		Directory: dumpDir, SQLPath: filepath.Join(dumpDir, "database.sql"), SHA256: digest, Size: int64(len(sql)),
	}}
	return r, func() {}
}

func TestServiceBackupBaadbaanExclusions(t *testing.T) {
	r, _ := fixture(t, "baadbaan")
	dir, err := Create(context.Background(), r)
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	m, err := Verify(dir)
	if err != nil {
		t.Fatal(err)
	}
	if m.Service != "baadbaan" || len(m.Files) != 2 {
		t.Fatalf("want database.sql and keep/record.txt, got %+v", m.Files)
	}
	if _, err := os.Stat(filepath.Join(dir, "storage", "app", "keep", "record.txt")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "storage", "app", "support.txt")); !os.IsNotExist(err) {
		t.Fatal("Baadbaan excluded file was included")
	}
}

func TestServiceBackupTechnicalDoesNotApplyBaadbaanExclusions(t *testing.T) {
	r, _ := fixture(t, "technical")
	dir, err := Create(context.Background(), r)
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	m, err := Verify(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Files) != 7 {
		t.Fatalf("technical must retain SQL plus six files: %+v", m.Files)
	}
}

func TestServiceBackupDetectsTamperedSQL(t *testing.T) {
	r, _ := fixture(t, "baadbaan")
	dir, err := Create(context.Background(), r)
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	if err := os.WriteFile(filepath.Join(dir, "database.sql"), []byte("changed"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Verify(dir); err == nil || !strings.Contains(err.Error(), "integrity mismatch") {
		t.Fatalf("expected SQL tamper rejection: %v", err)
	}
}

func TestServiceBackupRejectsSymlinkInStorage(t *testing.T) {
	r, _ := fixture(t, "technical")
	link := filepath.Join(r.StorageApp, "keep", "badlink")
	if err := os.Symlink(filepath.Join(r.StorageApp, "support.txt"), link); err != nil {
		t.Skip(err)
	}
	dir, err := Create(context.Background(), r)
	if err == nil {
		os.RemoveAll(dir)
		t.Fatal("expected symlink refusal")
	}
}

func TestServiceBackupRejectsUnexpectedAddedFile(t *testing.T) {
	r, _ := fixture(t, "baadbaan")
	dir, err := Create(context.Background(), r)
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	if err := os.WriteFile(filepath.Join(dir, "extra.txt"), []byte("untracked"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Verify(dir); err == nil {
		t.Fatal("expected undeclared file rejection")
	}
}

func TestServiceBackupRestoreFilesToCopy(t *testing.T) {
	r, _ := fixture(t, "baadbaan")
	backup, err := Create(context.Background(), r)
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(backup)
	target, err := RestoreStorageToCopy(context.Background(), backup)
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(filepath.Dir(filepath.Dir(target)))
	got, err := os.ReadFile(filepath.Join(target, "keep", "record.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "important" {
		t.Fatalf("restored unexpected data %q", got)
	}
	original, err := os.ReadFile(filepath.Join(r.StorageApp, "keep", "record.txt"))
	if err != nil || string(original) != "important" {
		t.Fatal("original source changed")
	}
}

func TestServiceBackupRestoreRejectsCorruptSnapshot(t *testing.T) {
	r, _ := fixture(t, "baadbaan")
	backup, err := Create(context.Background(), r)
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(backup)
	if err := os.WriteFile(filepath.Join(backup, "storage", "app", "keep", "record.txt"), []byte("altered"), 0600); err != nil {
		t.Fatal(err)
	}
	target, err := RestoreStorageToCopy(context.Background(), backup)
	if err == nil {
		os.RemoveAll(filepath.Dir(filepath.Dir(target)))
		t.Fatal("expected corrupt backup rejection")
	}
}

func TestServiceBackupRejectsSameSizeSQLTamper(t *testing.T) {
	r, _ := fixture(t, "baadbaan")
	dir, err := Create(context.Background(), r)
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "database.sql")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	data[0] ^= 1
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Verify(dir); err == nil || !strings.Contains(err.Error(), "integrity mismatch") {
		t.Fatalf("expected same-size tamper rejection: %v", err)
	}
}
