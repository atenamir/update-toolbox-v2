package application

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/atenamir/update-toolbox-v2/internal/dbbackup"
	"github.com/atenamir/update-toolbox-v2/internal/orchestrator"
	"github.com/atenamir/update-toolbox-v2/internal/runtimeconfig"
	"github.com/atenamir/update-toolbox-v2/internal/servicebackup"
)

func TestNativeRetentionKeepsNewestPerComponent(t *testing.T) {
	now := time.Now()
	all := []NativePruneCandidate{
		{Component: "baadbaan", Snapshot: "old", FinishedAt: now.Add(-10 * 24 * time.Hour)},
		{Component: "technical", Snapshot: "only-technical", FinishedAt: now.Add(-10 * 24 * time.Hour)},
		{Component: "baadbaan", Snapshot: "recent", FinishedAt: now.Add(-time.Hour)},
		{Component: "baadbaan", Snapshot: "too-recent", FinishedAt: now.Add(-2 * time.Hour)},
	}
	got := nativeRetentionCandidates(all, 1, now.Add(-24*time.Hour))
	if len(got) != 1 || got[0].Snapshot != "old" {
		t.Fatalf("incorrect native retention %+v", got)
	}
}

func TestNativePruneVerifiedArchivedSnapshots(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux durable snapshot fixture")
	}
	base, err := os.MkdirTemp(".", ".native-prune-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(base)
	base, err = filepath.Abs(base)
	if err != nil {
		t.Fatal(err)
	}
	cfg := runtimeconfig.Default()
	cfg.StagingExecution = true
	cfg.StateDir = filepath.Join(base, "state")
	cfg.DurableBackupDir = filepath.Join(base, "backup")
	storage := filepath.Join(base, "storage")
	dumpDir := filepath.Join(base, "dump")
	for _, dir := range []string{cfg.StateDir, cfg.DurableBackupDir, storage, dumpDir} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	sql := []byte("CREATE TABLE lab(id INT);")
	sum := sha256.Sum256(sql)
	digest := hex.EncodeToString(sum[:])
	dump := dbbackup.Result{Directory: dumpDir, SQLPath: filepath.Join(dumpDir, "database.sql"), SHA256: digest, Size: int64(len(sql)), Database: "lab"}
	meta, err := json.Marshal(map[string]any{"format_version": 1, "sha256": digest, "size": len(sql), "database": "lab"})
	if err != nil {
		t.Fatal(err)
	}
	for path, data := range map[string][]byte{dump.SQLPath: sql, filepath.Join(dumpDir, "integrity.json"): meta, filepath.Join(storage, "record"): []byte("fixture")} {
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	j, err := orchestrator.OpenJournal(cfg.StateDir)
	if err != nil {
		t.Fatal(err)
	}
	ids := map[string]string{}
	now := time.Now().UTC()
	for i, name := range []string{"old", "new", "current"} {
		id, err := orchestrator.NewOperationID()
		if err != nil {
			t.Fatal(err)
		}
		ids[name] = id
		workspace := filepath.Join(cfg.StateDir, "update-"+name)
		if err := os.Mkdir(workspace, 0700); err != nil {
			t.Fatal(err)
		}
		native := cfg
		native.Services = map[string]runtimeconfig.ServiceInventory{"baadbaan": {DatabaseName: "lab"}}
		r := stagingRunner{workspace: workspace, sources: map[string]string{"baadbaan": "1"}, nativeConfig: &native}
		if err := r.BindOperation(id); err != nil {
			t.Fatal(err)
		}
		if _, err := servicebackup.CreateDurable(context.Background(), servicebackup.Request{Service: "baadbaan", StorageApp: storage, DatabaseDump: dump}, cfg.DurableBackupDir, id, "1"); err != nil {
			t.Fatal(err)
		}
		lock, err := j.Acquire()
		if err != nil {
			t.Fatal(err)
		}
		m, err := orchestrator.NewStateManager(orchestrator.ExecutionPlan{FromVersion: "1", ToVersion: "2", Steps: []orchestrator.Step{{Number: 1, Component: "baadbaan", Action: orchestrator.ActionVerify}}})
		if err != nil {
			t.Fatal(err)
		}
		if err := m.StartStep(1); err != nil {
			t.Fatal(err)
		}
		if err := m.SucceedStep(1); err != nil {
			t.Fatal(err)
		}
		s := m.Snapshot()
		at := now.Add(time.Duration(i) * time.Minute)
		s.Steps[0].StartedAt = &at
		s.Steps[0].FinishedAt = &at
		if err := j.Save(lock, id, s); err != nil {
			t.Fatal(err)
		}
		if name != "current" {
			if err := j.ArchiveSucceeded(lock); err != nil {
				t.Fatal(err)
			}
		}
		if err := lock.Release(); err != nil {
			t.Fatal(err)
		}
	}
	unknown := filepath.Join(cfg.DurableBackupDir, "unbound-data")
	if err := os.Mkdir(unknown, 0700); err != nil {
		t.Fatal(err)
	}
	for _, apply := range []bool{false, true} {
		got, err := pruneNativeSnapshots(context.Background(), cfg, 1, 24*time.Hour, apply, now.Add(72*time.Hour))
		if err != nil || len(got) != 1 || got[0].OperationID != ids["old"] || got[0].Removed != apply {
			t.Fatalf("unexpected native prune %v %v", got, err)
		}
	}
	if _, err := os.Stat(filepath.Join(cfg.DurableBackupDir, ids["old"]+"-baadbaan")); !os.IsNotExist(err) {
		t.Fatal("old snapshot was not removed")
	}
	for _, p := range []string{unknown, filepath.Join(cfg.StateDir, "update-old", "recovery-plan.json"), filepath.Join(cfg.DurableBackupDir, ids["new"]+"-baadbaan"), filepath.Join(cfg.DurableBackupDir, ids["current"]+"-baadbaan")} {
		if _, err := os.Stat(p); err != nil {
			t.Fatal("protected data removed", err)
		}
	}
}
