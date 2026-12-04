package orchestrator

import "testing"

func TestProgressTracksCompletedSteps(t *testing.T) {
	s := ExecutionSnapshot{Status: ExecutionRunning, Steps: []StepState{{Status: StatusSucceeded}, {Status: StatusRunning, Step: Step{Command: "apply"}}, {Status: StatusPending}}}
	p := s.Progress()
	if p.Percent != 33 || p.CurrentStage != "apply" || p.CompletedSteps != 1 {
		t.Fatalf("invalid progress %+v", p)
	}
	s.Status = ExecutionFailed
	s.Steps[1].Status = StatusFailed
	if p := s.Progress(); p.Percent != 33 || p.Status != ExecutionFailed {
		t.Fatalf("invalid failure progress %+v", p)
	}
	s.Status = ExecutionSucceeded
	for i := range s.Steps {
		s.Steps[i].Status = StatusSucceeded
	}
	if p := s.Progress(); p.Percent != 100 || p.CompletedSteps != 3 {
		t.Fatalf("invalid success progress %+v", p)
	}
}
