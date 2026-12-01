package orchestrator

import (
	"errors"
	"testing"
)

func testExecutionPlan() ExecutionPlan {
	return ExecutionPlan{
		FromVersion: "1.0.0",
		ToVersion:   "1.1.0",
		Steps: []Step{
			{
				Number:    1,
				Component: "baadbaan",
				Action:    ActionPreflight,
			},
			{
				Number:    2,
				Component: "baadbaan",
				Action:    ActionBackup,
			},
			{
				Number:    3,
				Component: "baadbaan",
				Action:    ActionApply,
			},
		},
	}
}

func TestStateManagerSuccessfulExecution(t *testing.T) {
	manager, err := NewStateManager(testExecutionPlan())
	if err != nil {
		t.Fatal(err)
	}

	initial := manager.Snapshot()

	if initial.Status != ExecutionPending {
		t.Fatalf("unexpected initial status: %s", initial.Status)
	}

	for i, step := range initial.Steps {
		if step.Status != StatusPending {
			t.Fatalf("step %d should be pending", i+1)
		}
	}

	for number := 1; number <= 3; number++ {
		if err := manager.StartStep(number); err != nil {
			t.Fatalf("start step %d: %v", number, err)
		}

		running := manager.Snapshot()
		if running.Steps[number-1].Status != StatusRunning {
			t.Fatalf("step %d is not running", number)
		}

		if running.Steps[number-1].StartedAt == nil {
			t.Fatalf("step %d has no start time", number)
		}

		if err := manager.SucceedStep(number); err != nil {
			t.Fatalf("complete step %d: %v", number, err)
		}
	}

	final := manager.Snapshot()

	if final.Status != ExecutionSucceeded {
		t.Fatalf(
			"expected succeeded, got %s",
			final.Status,
		)
	}

	for _, step := range final.Steps {
		if step.Status != StatusSucceeded ||
			step.FinishedAt == nil {
			t.Fatalf("step not completed: %+v", step)
		}
	}
}

func TestStateManagerRejectsOutOfOrderExecution(t *testing.T) {
	manager, err := NewStateManager(testExecutionPlan())
	if err != nil {
		t.Fatal(err)
	}

	if err := manager.StartStep(2); err == nil {
		t.Fatal("expected out-of-order error")
	}

	if err := manager.StartStep(1); err != nil {
		t.Fatal(err)
	}

	if err := manager.StartStep(2); err == nil {
		t.Fatal("step 2 must wait for step 1")
	}

	if err := manager.SucceedStep(2); err == nil {
		t.Fatal("cannot complete a pending step")
	}

	if err := manager.StartStep(1); err == nil {
		t.Fatal("cannot start an already running step")
	}

	if err := manager.SucceedStep(1); err != nil {
		t.Fatal(err)
	}

	if err := manager.SucceedStep(1); err == nil {
		t.Fatal("cannot complete the same step twice")
	}
}

func TestStateManagerStopsAfterFailure(t *testing.T) {
	manager, err := NewStateManager(testExecutionPlan())
	if err != nil {
		t.Fatal(err)
	}

	if err := manager.StartStep(1); err != nil {
		t.Fatal(err)
	}

	if err := manager.SucceedStep(1); err != nil {
		t.Fatal(err)
	}

	if err := manager.StartStep(2); err != nil {
		t.Fatal(err)
	}

	if err := manager.FailStep(
		2,
		errors.New("backup failed"),
	); err != nil {
		t.Fatal(err)
	}

	snapshot := manager.Snapshot()

	if snapshot.Status != ExecutionFailed {
		t.Fatal("execution should be failed")
	}

	if snapshot.Steps[1].Status != StatusFailed {
		t.Fatal("backup step should be failed")
	}

	if snapshot.Steps[1].Error != "backup failed" {
		t.Fatal("failure reason was not recorded")
	}

	if snapshot.Steps[2].Status != StatusPending {
		t.Fatal("apply step should remain pending")
	}

	if err := manager.StartStep(3); err == nil {
		t.Fatal("execution continued after failure")
	}
}

func TestStateManagerRejectsInvalidTransitions(t *testing.T) {
	manager, err := NewStateManager(testExecutionPlan())
	if err != nil {
		t.Fatal(err)
	}

	if err := manager.StartStep(0); err == nil {
		t.Fatal("expected invalid step error")
	}

	if err := manager.StartStep(4); err == nil {
		t.Fatal("expected out-of-range step error")
	}

	if err := manager.FailStep(
		1,
		errors.New("not running"),
	); err == nil {
		t.Fatal("cannot fail a pending step")
	}

	if err := manager.StartStep(1); err != nil {
		t.Fatal(err)
	}

	if err := manager.FailStep(1, nil); err == nil {
		t.Fatal("expected error for nil failure reason")
	}
}

func TestStateManagerSnapshotIsIndependent(t *testing.T) {
	manager, err := NewStateManager(testExecutionPlan())
	if err != nil {
		t.Fatal(err)
	}

	if err := manager.StartStep(1); err != nil {
		t.Fatal(err)
	}

	snapshot := manager.Snapshot()

	snapshot.Steps[0].Status = StatusFailed
	snapshot.Steps[0].Step.Component = "changed"

	if snapshot.Steps[0].StartedAt == nil {
		t.Fatal("expected start time")
	}

	*snapshot.Steps[0].StartedAt =
		snapshot.Steps[0].StartedAt.AddDate(1, 0, 0)

	fresh := manager.Snapshot()

	if fresh.Steps[0].Status != StatusRunning {
		t.Fatal("snapshot modified internal status")
	}

	if fresh.Steps[0].Step.Component != "baadbaan" {
		t.Fatal("snapshot modified internal component")
	}

	if fresh.Steps[0].StartedAt.Equal(
		*snapshot.Steps[0].StartedAt,
	) {
		t.Fatal("snapshot modified internal timestamp")
	}
}

func TestNewStateManagerRejectsInvalidPlan(t *testing.T) {
	plan := testExecutionPlan()
	plan.Steps[1].Number = 9

	if _, err := NewStateManager(plan); err == nil {
		t.Fatal("expected invalid step number error")
	}

	plan = testExecutionPlan()
	plan.Steps[0].Action = "unknown"

	if _, err := NewStateManager(plan); err == nil {
		t.Fatal("expected unsupported action error")
	}
}
