package application

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/atenamir/update-toolbox-v2/internal/orchestrator"
	"github.com/atenamir/update-toolbox-v2/internal/runtimeconfig"
)

func TestPrunePreservesCurrentAndUnresolvedWorkspaces(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux staging")
	}
	state, err := os.MkdirTemp(".", ".prune-fixture-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(state)
	state, err = filepath.Abs(state)
	if err != nil {
		t.Fatal(err)
	}
	cfg := runtimeconfig.Default()
	cfg.StagingExecution = true
	cfg.StateDir = state
	j, err := orchestrator.OpenJournal(state)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"native", "old", "recent", "current"} {
		id, err := orchestrator.NewOperationID()
		if err != nil {
			t.Fatal(err)
		}
		dir := filepath.Join(state, "update-"+name)
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
		r := stagingRunner{workspace: dir}
		if name == "native" {
			// Even when its external backup is unavailable, preserve the
			// operation-bound inventory for an operator to reconcile.
			r.nativeConfig = &runtimeconfig.Config{DurableBackupDir: "/var/lib/toolbox-backups"}
		}
		if err := r.BindOperation(id); err != nil {
			t.Fatal(err)
		}
		lock, err := j.Acquire()
		if err != nil {
			t.Fatal(err)
		}
		m, err := orchestrator.NewStateManager(orchestrator.ExecutionPlan{FromVersion: "1.0", ToVersion: "2.0", Steps: []orchestrator.Step{{Number: 1, Component: "baadbaan", Action: orchestrator.ActionVerify}}})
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
		past := time.Now().UTC().Add(-48 * time.Hour)
		if name == "old" {
			past = past.Add(-24 * time.Hour)
		} else if name == "native" {
			past = past.Add(-48 * time.Hour)
		}
		s.Steps[0].StartedAt = &past
		s.Steps[0].FinishedAt = &past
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
	if err := os.Mkdir(filepath.Join(state, "update-orphan"), 0700); err != nil {
		t.Fatal(err)
	}
	for _, apply := range []bool{false, true} {
		got, err := PruneCompletedStaging(context.Background(), cfg, 1, 24*time.Hour, apply)
		if err != nil || len(got) != 1 || got[0].Workspace != "update-old" || got[0].Removed != apply {
			t.Fatalf("unexpected prune %v %v", got, err)
		}
		_, err = os.Stat(filepath.Join(state, "update-old"))
		if apply != os.IsNotExist(err) {
			t.Fatalf("old workspace state %v", err)
		}
	}
	for _, name := range []string{"update-native", "update-recent", "update-current", "update-orphan", "history", "state.json"} {
		if _, err := os.Stat(filepath.Join(state, name)); err != nil {
			t.Fatal(err)
		}
	}
}
