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
	"github.com/atenamir/update-toolbox-v2/internal/servicebackup"
)

type NativePruneCandidate struct {
	OperationID string    `json:"operation_id"`
	Component   string    `json:"component"`
	Snapshot    string    `json:"snapshot"`
	FinishedAt  time.Time `json:"finished_at"`
	Removed     bool      `json:"removed"`
}

// PruneNativeSnapshots retains current/unresolved backups and at least keep
// verified archived snapshots per component. Recovery plans and history are
// never deleted. Unknown, incomplete or corrupt snapshots are not removed.
func PruneNativeSnapshots(ctx context.Context, cfg runtimeconfig.Config, keep int, age time.Duration, apply bool) ([]NativePruneCandidate, error) {
	return pruneNativeSnapshots(ctx, cfg, keep, age, apply, time.Now())
}

func pruneNativeSnapshots(ctx context.Context, cfg runtimeconfig.Config, keep int, age time.Duration, apply bool, now time.Time) (result []NativePruneCandidate, resultErr error) {
	if ctx == nil || runtime.GOOS != "linux" || !cfg.StagingExecution || cfg.DurableBackupDir == "" || keep < 1 || age < 24*time.Hour {
		return nil, errors.New("private Linux staging backup inventory and minimum retention required")
	}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	parent := cfg.DurableBackupDir
	resolved, err := filepath.EvalSymlinks(parent)
	if err != nil || resolved != parent {
		return nil, errors.New("trusted durable backup directory required")
	}
	info, err := os.Lstat(parent)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() || info.Mode().Perm()&0077 != 0 {
		return nil, errors.New("private durable backup directory required")
	}
	j, err := orchestrator.OpenJournal(cfg.StateDir)
	if err != nil {
		return nil, err
	}
	lock, err := j.Acquire()
	if err != nil {
		return nil, err
	}
	defer func() { resultErr = errors.Join(resultErr, lock.Release()) }()
	current, state, err := j.Load()
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if err == nil && state.Status != orchestrator.ExecutionSucceeded {
		return nil, errors.New("unresolved operation blocks native cleanup")
	}
	root, err := os.OpenRoot(cfg.StateDir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	backupRoot, err := os.OpenRoot(parent)
	if err != nil {
		return nil, err
	}
	defer backupRoot.Close()
	entries, err := os.ReadDir(cfg.StateDir)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	var eligible []NativePruneCandidate
	identities := map[string]os.FileInfo{}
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
		history, err := j.LoadHistory(id)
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
			return nil, errors.New("ambiguous native snapshot binding")
		}
		seen[id] = true
		if plan.NativeBackupDir != parent {
			continue
		}
		finished := history.Steps[len(history.Steps)-1].FinishedAt
		if finished == nil {
			return nil, errors.New("missing successful completion time")
		}
		for _, component := range []string{"baadbaan", "technical"} {
			source, ok := plan.Sources[component]
			if !ok {
				continue
			}
			inventory, ok := plan.NativeServices[component]
			if !ok || inventory.DatabaseName == "" {
				return nil, errors.New("missing native snapshot inventory")
			}
			name := id + "-" + component
			before, err := backupRoot.Lstat(name)
			if errors.Is(err, os.ErrNotExist) {
				continue
			} else if err != nil {
				return nil, err
			}
			if !before.IsDir() {
				return nil, errors.New("invalid native snapshot directory")
			}
			if _, err := servicebackup.VerifyOperationSnapshot(filepath.Join(parent, name), id, component, source, inventory.DatabaseName); err != nil {
				return nil, fmt.Errorf("native cleanup verification: %w", err)
			}
			after, err := backupRoot.Lstat(name)
			if err != nil || !os.SameFile(before, after) {
				return nil, errors.New("native snapshot changed during verification")
			}
			identities[name] = after
			eligible = append(eligible, NativePruneCandidate{OperationID: id, Component: component, Snapshot: name, FinishedAt: *finished})
		}
	}
	for _, candidate := range nativeRetentionCandidates(eligible, keep, now.Add(-age)) {
		if err := ctx.Err(); err != nil {
			return result, err
		}
		if apply {
			// Only the operation-bound directory verified above is removed; the
			// archive and original recovery metadata remain for audit/reconciliation.
			info, err := backupRoot.Lstat(candidate.Snapshot)
			if err != nil || !info.IsDir() || !os.SameFile(info, identities[candidate.Snapshot]) {
				return result, errors.New("native snapshot changed before deletion")
			}
			if err := backupRoot.RemoveAll(candidate.Snapshot); err != nil {
				return result, err
			}
			d, err := os.Open(parent)
			if err != nil {
				return result, err
			}
			if err := errors.Join(d.Sync(), d.Close()); err != nil {
				return result, err
			}
			candidate.Removed = true
		}
		result = append(result, candidate)
	}
	return result, nil
}

func nativeRetentionCandidates(all []NativePruneCandidate, keep int, cutoff time.Time) []NativePruneCandidate {
	sort.Slice(all, func(i, j int) bool {
		if all[i].FinishedAt.Equal(all[j].FinishedAt) {
			return all[i].Snapshot < all[j].Snapshot
		}
		return all[i].FinishedAt.After(all[j].FinishedAt)
	})
	counts := map[string]int{}
	var result []NativePruneCandidate
	for _, c := range all {
		counts[c.Component]++
		if counts[c.Component] <= keep || c.FinishedAt.After(cutoff) {
			continue
		}
		result = append(result, c)
	}
	return result
}
