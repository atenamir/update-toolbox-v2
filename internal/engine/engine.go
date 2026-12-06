// Package engine coordinates verified update steps and persists each transition.
// Specific host/Docker service operations are injected and must provide their
// own idempotency, backup and rollback guarantees.
package engine

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/atenamir/update-toolbox-v2/internal/orchestrator"
)

// StepRunner performs exactly one authorized step. Implementations must not
// accept arbitrary untrusted shell strings. Real runners are not wired yet.
type StepRunner interface {
	RunStep(context.Context, orchestrator.Step) error
}

// FailureHandler performs compensation before the operation lock is released.
// The journal remains failed/interrupted even when compensation succeeds.
type FailureHandler interface {
	RecoverFailure(context.Context) error
}

// OperationBinder links durable runner artifacts to the journal operation ID
// before any external step is allowed to execute.
type OperationBinder interface {
	BindOperation(string) error
}

// ProgressObserver receives only successfully persisted checkpoints. The
// terminal successful result is returned after lock release instead.
type ProgressObserver interface {
	ObserveProgress(Result)
}

type Result struct {
	OperationID string                         `json:"operation_id"`
	State       orchestrator.ExecutionSnapshot `json:"state"`
}

// ExecuteVerifiedPlan persists pending, running, completed and failed step
// states around a supplied plan. It never silently resumes an interrupted or
// failed operation and never deletes stale locks automatically. The caller must
// have authenticated the artifact, checked host+installed versions and
// assembled a plan immediately before calling this function.
func ExecuteVerifiedPlan(ctx context.Context, journal *orchestrator.Journal, plan orchestrator.ExecutionPlan, runner StepRunner) (Result, error) {
	return ExecuteVerifiedPlanWithOptions(ctx, journal, plan, runner, Options{})
}

type Options struct {
	RecoveryTimeout time.Duration
	// BeforeStart runs under the common operation lock, before journal publication.
	BeforeStart func() error
	// OperationID is reserved by a trusted server before accepting an async job.
	OperationID string
}

func ExecuteVerifiedPlanWithOptions(
	ctx context.Context, journal *orchestrator.Journal,
	plan orchestrator.ExecutionPlan, runner StepRunner, opts Options,
) (result Result, resultErr error) {
	if opts.RecoveryTimeout == 0 {
		opts.RecoveryTimeout = 30 * time.Minute
	}
	if opts.RecoveryTimeout < 0 || opts.RecoveryTimeout > 24*time.Hour {
		return Result{}, errors.New("invalid recovery timeout")
	}
	var zero Result
	if ctx == nil || runner == nil || journal == nil {
		return zero, errors.New("context, journal and step runner are required")
	}
	if err := ctx.Err(); err != nil {
		return zero, err
	}
	manager, err := orchestrator.NewStateManager(plan)
	if err != nil {
		return zero, err
	}
	lock, err := journal.Acquire()
	if err != nil {
		return zero, fmt.Errorf("acquire operation lock: %w", err)
	}
	persistenceFailed := false
	defer func() {
		var releaseErr error
		if persistenceFailed {
			releaseErr = lock.RetainForRecovery()
		} else {
			releaseErr = lock.Release()
		}
		if releaseErr != nil {
			if resultErr == nil {
				resultErr = fmt.Errorf("release operation lock: %w", releaseErr)
			} else {
				resultErr = errors.Join(resultErr, fmt.Errorf("release operation lock: %w", releaseErr))
			}
		}
	}()

	if opts.BeforeStart != nil {
		if err := opts.BeforeStart(); err != nil {
			return zero, err
		}
	}
	// Fail closed on ANY previous journal until an operator has inspected and
	// archived the previous operation under an explicit recovery procedure.
	if oldID, old, err := journal.Load(); err == nil {
		if old.Status != orchestrator.ExecutionSucceeded {
			return zero, fmt.Errorf("previous operation %q (%s) requires reconciliation before a new run", oldID, old.Status)
		}
		if err := journal.ArchiveSucceeded(lock); err != nil {
			persistenceFailed = true
			return zero, fmt.Errorf("archive successful previous operation: %w", err)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return zero, fmt.Errorf("cannot safely read previous operation journal: %w", err)
	}

	id := opts.OperationID
	if id == "" {
		id, err = orchestrator.NewOperationID()
		if err != nil {
			return zero, err
		}
	}
	if !orchestrator.ValidOperationID(id) {
		return zero, errors.New("invalid reserved operation ID")
	}
	if _, err := journal.LoadHistory(id); err == nil {
		return zero, errors.New("operation ID already archived")
	} else if !errors.Is(err, os.ErrNotExist) {
		return zero, err
	}
	// Persist the recovery plan before publishing the pending journal.
	// Neither step may invoke external commands. If journal.Save returns
	// an error after rename, keep the bound workspace for reconciliation.
	if binder, ok := runner.(OperationBinder); ok {
		if err := binder.BindOperation(id); err != nil {
			return zero, fmt.Errorf("bind operation artifacts: %w", err)
		}
	}
	persist := func() error {
		snapshot := manager.Snapshot()
		err := journal.Save(lock, id, snapshot)
		if err != nil {
			persistenceFailed = true
		} else if observer, ok := runner.(ProgressObserver); ok && snapshot.Status != orchestrator.ExecutionSucceeded {
			observer.ObserveProgress(Result{OperationID: id, State: snapshot})
		}
		return err
	}
	if err := persist(); err != nil {
		return Result{OperationID: id, State: manager.Snapshot()}, err
	}
	if recovery, ok := runner.(FailureHandler); ok {
		defer func() {
			if resultErr == nil || persistenceFailed {
				// With an uncertain checkpoint, do not perform further external
				// mutations; preserve the lock for offline reconciliation.
				return
			}
			recoveryCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), opts.RecoveryTimeout)
			defer cancel()
			if err := recovery.RecoverFailure(recoveryCtx); err != nil {
				resultErr = errors.Join(resultErr, fmt.Errorf("compensation failed: %w", err))
			}
		}()
	}
	for _, step := range plan.Steps {
		if err := ctx.Err(); err != nil {
			if cancelErr := manager.CancelBetweenSteps(); cancelErr != nil {
				return Result{OperationID: id, State: manager.Snapshot()}, errors.Join(err, cancelErr)
			}
			return Result{OperationID: id, State: manager.Snapshot()}, errors.Join(err, persist())
		}
		if err := manager.StartStep(step.Number); err != nil {
			return Result{OperationID: id, State: manager.Snapshot()}, err
		}
		if err := persist(); err != nil {
			return Result{OperationID: id, State: manager.Snapshot()}, err
		}

		runErr := runner.RunStep(ctx, step)
		if runErr != nil {
			// Avoid persisting full, potentially credential-bearing command output.
			safeErr := errors.New("step execution failed; consult protected service logs")
			if failErr := manager.FailStep(step.Number, safeErr); failErr != nil {
				return Result{OperationID: id, State: manager.Snapshot()}, failErr
			}
			if saveErr := persist(); saveErr != nil {
				return Result{OperationID: id, State: manager.Snapshot()}, fmt.Errorf("step failed and journal persistence failed: %w", saveErr)
			}
			return Result{OperationID: id, State: manager.Snapshot()}, fmt.Errorf("step %d %s/%s: %w", step.Number, step.Component, step.Action, runErr)
		}
		if err := manager.SucceedStep(step.Number); err != nil {
			return Result{OperationID: id, State: manager.Snapshot()}, err
		}
		if err := persist(); err != nil {
			return Result{OperationID: id, State: manager.Snapshot()}, err
		}
	}
	result = Result{OperationID: id, State: manager.Snapshot()}
	if result.State.Status != orchestrator.ExecutionSucceeded {
		return result, fmt.Errorf("execution did not complete successfully: %s", strings.TrimSpace(string(result.State.Status)))
	}
	return result, nil
}
