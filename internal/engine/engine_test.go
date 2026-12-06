package engine

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/atenamir/update-toolbox-v2/internal/orchestrator"
)

type fakeRunner struct {
	steps  []int
	failAt int
}

func (r *fakeRunner) RunStep(_ context.Context, s orchestrator.Step) error {
	r.steps = append(r.steps, s.Number)
	if s.Number == r.failAt {
		return errors.New("sensitive-secret-should-not-enter-journal")
	}
	return nil
}
func plan() orchestrator.ExecutionPlan {
	return orchestrator.ExecutionPlan{FromVersion: "v1.0.0", ToVersion: "v1.1.0", Steps: []orchestrator.Step{
		{Number: 1, Component: "baadbaan", Action: orchestrator.ActionPreflight},
		{Number: 2, Component: "baadbaan", Action: orchestrator.ActionBackup},
		{Number: 3, Component: "baadbaan", Action: orchestrator.ActionApply},
		{Number: 4, Component: "baadbaan", Action: orchestrator.ActionVerify},
	}}
}
func journal(t *testing.T) *orchestrator.Journal {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "state")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	j, err := orchestrator.OpenJournal(dir)
	if err != nil {
		t.Fatal(err)
	}
	return j
}
func TestExecutionPersistsAllCompletedSteps(t *testing.T) {
	j := journal(t)
	runner := &fakeRunner{}
	result, err := ExecuteVerifiedPlan(context.Background(), j, plan(), runner)
	if err != nil {
		t.Fatal(err)
	}
	if result.State.Status != orchestrator.ExecutionSucceeded || len(runner.steps) != 4 {
		t.Fatalf("unexpected result %+v, steps %v", result, runner.steps)
	}
	id, stored, err := j.Load()
	if err != nil {
		t.Fatal(err)
	}
	if id != result.OperationID || stored.Status != orchestrator.ExecutionSucceeded {
		t.Fatalf("journal lost successful execution: %s %+v", id, stored)
	}
	// A completed run can be archived; the next run gets a new ID.
	second, err := ExecuteVerifiedPlan(context.Background(), j, plan(), &fakeRunner{})
	if err != nil {
		t.Fatalf("new run after success: %v", err)
	}
	if second.OperationID == id {
		t.Fatal("reused operation ID")
	}
	if _, err := j.LoadHistory(id); err != nil {
		t.Fatalf("previous run not archived: %v", err)
	}
}
func TestExecutionPersistsFailureWithoutSecret(t *testing.T) {
	j := journal(t)
	runner := &fakeRunner{failAt: 3}
	result, err := ExecuteVerifiedPlan(context.Background(), j, plan(), runner)
	if err == nil {
		t.Fatal("expected failure")
	}
	if result.State.Status != orchestrator.ExecutionFailed {
		t.Fatalf("expected failed, got %+v", result.State)
	}
	_, stored, err := j.Load()
	if err != nil {
		t.Fatal(err)
	}
	if stored.Steps[2].Status != orchestrator.StatusFailed {
		t.Fatal("failed step missing")
	}
	if stored.Steps[2].Error != "step execution failed; consult protected service logs" {
		t.Fatalf("sensitive runner output leaked into journal: %q", stored.Steps[2].Error)
	}
	if _, err := ExecuteVerifiedPlan(context.Background(), j, plan(), &fakeRunner{}); err == nil {
		t.Fatal("failed run must block subsequent execution")
	}
	if len(runner.steps) != 3 {
		t.Fatalf("should stop on failing step: %v", runner.steps)
	}
}
func TestExecutionRejectsBadPlanAndDependencies(t *testing.T) {
	j := journal(t)
	if _, err := ExecuteVerifiedPlan(context.Background(), j, orchestrator.ExecutionPlan{}, &fakeRunner{}); err == nil {
		t.Fatal("invalid plan accepted")
	}
	if _, err := ExecuteVerifiedPlan(context.Background(), j, plan(), nil); err == nil {
		t.Fatal("missing runner accepted")
	}
}

type compensatingRunner struct {
	fakeRunner
	journal   *orchestrator.Journal
	recovered bool
	bound     string
}

func (r *compensatingRunner) BindOperation(id string) error {
	r.bound = id
	return nil
}

func (r *compensatingRunner) RecoverFailure(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	lock, err := r.journal.Acquire()
	if err == nil {
		_ = lock.Release()
		return errors.New("compensation ran outside the operation lock")
	}
	r.recovered = true
	return nil
}

func TestCompensationRunsBeforeUnlockAndBindsOperation(t *testing.T) {
	j := journal(t)
	r := &compensatingRunner{fakeRunner: fakeRunner{failAt: 3}, journal: j}
	result, err := ExecuteVerifiedPlan(context.Background(), j, plan(), r)
	if err == nil || !r.recovered || result.OperationID == "" || r.bound != result.OperationID {
		t.Fatalf("operation binding or compensation failed: %+v %v", result, err)
	}
	lock, err := j.Acquire()
	if err != nil {
		t.Fatal(err)
	}
	if err := lock.Release(); err != nil {
		t.Fatal(err)
	}
}

type failingBinder struct {
	fakeRunner
}

func (r *failingBinder) BindOperation(string) error {
	return errors.New("recovery plan publication failed")
}

func TestBindingFailureDoesNotPublishJournalOrExecuteSteps(t *testing.T) {
	j := journal(t)
	r := &failingBinder{}
	result, err := ExecuteVerifiedPlan(context.Background(), j, plan(), r)
	if err == nil || result.OperationID != "" || len(r.steps) != 0 {
		t.Fatalf("binding failure not fail-closed: %+v %v", result, err)
	}
	if _, _, err := j.Load(); !os.IsNotExist(err) {
		t.Fatalf("journal published without recovery plan: %v", err)
	}
	if _, err := ExecuteVerifiedPlan(context.Background(), j, plan(), &fakeRunner{}); err != nil {
		t.Fatalf("binding failure blocked next safe run: %v", err)
	}
}

type journalFaultRunner struct {
	fakeRunner
	dir string
}

func (r *journalFaultRunner) RunStep(ctx context.Context, s orchestrator.Step) error {
	if err := r.fakeRunner.RunStep(ctx, s); err != nil {
		return err
	}
	if s.Number == 3 {
		// Simulate failure to publish a checkpoint after the apply side effect.
		if err := os.Rename(filepath.Join(r.dir, "state.json"), filepath.Join(r.dir, "prior.json")); err != nil {
			return err
		}
		return os.Mkdir(filepath.Join(r.dir, "state.json"), 0700)
	}
	return nil
}

func TestJournalPublicationFailureRetainsOperationLock(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	j, err := orchestrator.OpenJournal(dir)
	if err != nil {
		t.Fatal(err)
	}
	runner := &journalFaultRunner{dir: dir}
	result, err := ExecuteVerifiedPlan(context.Background(), j, plan(), runner)
	if err == nil || result.OperationID == "" || len(runner.steps) != 3 {
		t.Fatalf("expected failed publication after apply: %+v %v", result, err)
	}
	if err := os.Remove(filepath.Join(dir, "state.json")); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(dir, "prior.json"), filepath.Join(dir, "state.json")); err != nil {
		t.Fatal(err)
	}
	if lock, err := j.Acquire(); err == nil {
		_ = lock.Release()
		t.Fatal("uncertain persistence allowed a new operation")
	}
}

type cancelBetweenRunner struct {
	cancel context.CancelFunc
	calls  int
}

func (r *cancelBetweenRunner) RunStep(_ context.Context, _ orchestrator.Step) error {
	r.calls++
	r.cancel()
	return nil
}
func TestCancellationBetweenStepsPersistsTerminalState(t *testing.T) {
	j := journal(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r := &cancelBetweenRunner{cancel: cancel}
	out, err := ExecuteVerifiedPlan(ctx, j, plan(), r)
	if !errors.Is(err, context.Canceled) || out.State.Status != orchestrator.ExecutionCancelled || r.calls != 1 {
		t.Fatalf("invalid cancellation %+v %v", out, err)
	}
	_, s, err := j.Load()
	if err != nil || s.Status != orchestrator.ExecutionCancelled || s.Steps[1].Status != orchestrator.StatusPending {
		t.Fatalf("invalid saved cancellation %+v %v", s, err)
	}
}
