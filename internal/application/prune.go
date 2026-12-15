package application

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/atenamir/update-toolbox-v2/internal/orchestrator"
	"github.com/atenamir/update-toolbox-v2/internal/runtimeconfig"
)

type PruneCandidate struct {
	OperationID string    `json:"operation_id"`
	Workspace   string    `json:"workspace"`
	FinishedAt  time.Time `json:"finished_at"`
	Removed     bool      `json:"removed"`
}

// PruneCompletedStaging removes only workspaces bound to independently
// verified successful history records, under the operation lock. Never
// delete the current, unresolved, reconciled, or unbound operation. Durable
// service backup directories and all journal history are outside its scope.
// The default CLI invocation is a dry run.
func PruneCompletedStaging(ctx context.Context, cfg runtimeconfig.Config, keep int, minAge time.Duration, apply bool) (result []PruneCandidate, resultErr error) {
	if ctx == nil || runtime.GOOS != "linux" || !cfg.ExecutionEnabled() {
		return nil, errors.New("Linux execution configuration required")
	}
	if keep < 1 || minAge < 24*time.Hour {
		return nil, errors.New("retain at least one archived workspace and at least 24 hours of history")
	}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	journal, err := orchestrator.OpenJournal(cfg.StateDir)
	if err != nil {
		return nil, err
	}
	lock, err := journal.Acquire()
	if err != nil {
		return nil, err
	}
	defer func() { resultErr = errors.Join(resultErr, lock.Release()) }()
	current, state, err := journal.Load()
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if err == nil && state.Status != orchestrator.ExecutionSucceeded {
		return nil, errors.New("unresolved operation blocks cleanup")
	}
	root, err := os.OpenRoot(cfg.StateDir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	entries, err := os.ReadDir(cfg.StateDir)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	var eligible []PruneCandidate
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if !entry.IsDir() || !strings.HasPrefix(entry.Name(), "update-") {
			continue
		}
		marker, err := readRecoveryMarker(root, filepath.Join(entry.Name(), "operation-id"))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		id := strings.TrimSuffix(marker, "\n")
		if id == current {
			continue
		}
		history, err := journal.LoadHistory(id)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		plan, err := readRecoveryPlan(root, filepath.Join(entry.Name(), "recovery-plan.json"))
		if err != nil {
			return nil, err
		}
		if plan.OperationID != id || seen[id] {
			return nil, errors.New("ambiguous workspace binding")
		}
		seen[id] = true
		// Native snapshots live outside the update workspace. The recovery
		// plan is their only durable source-version/database binding.
		// Do not orphan a retained backup by pruning this metadata.
		if plan.NativeBackupDir != "" {
			continue
		}
		last := history.Steps[len(history.Steps)-1].FinishedAt
		if last == nil {
			return nil, errors.New("archived operation has no completion time")
		}
		eligible = append(eligible, PruneCandidate{OperationID: id, Workspace: entry.Name(), FinishedAt: *last})
	}
	sort.Slice(eligible, func(i, j int) bool {
		if eligible[i].FinishedAt.Equal(eligible[j].FinishedAt) {
			return eligible[i].OperationID < eligible[j].OperationID
		}
		return eligible[i].FinishedAt.After(eligible[j].FinishedAt)
	})
	cutoff := time.Now().UTC().Add(-minAge)
	for i, candidate := range eligible {
		if i < keep || candidate.FinishedAt.After(cutoff) {
			continue
		}
		if err := ctx.Err(); err != nil {
			return result, err
		}
		if apply {
			marker, err := readRecoveryMarker(root, filepath.Join(candidate.Workspace, "operation-id"))
			if err != nil || marker != candidate.OperationID+"\n" {
				return result, errors.New("workspace identity changed before cleanup")
			}
			info, err := root.Lstat(candidate.Workspace)
			if err != nil || !info.IsDir() {
				return result, errors.New("workspace changed before cleanup")
			}
			if err := root.RemoveAll(candidate.Workspace); err != nil {
				return result, fmt.Errorf("remove archived workspace: %w", err)
			}
			candidate.Removed = true
		}
		result = append(result, candidate)
	}
	if apply && len(result) > 0 {
		d, err := os.Open(cfg.StateDir)
		if err != nil {
			return result, err
		}
		if err := errors.Join(d.Sync(), d.Close()); err != nil {
			return result, err
		}
	}
	return result, nil
}
