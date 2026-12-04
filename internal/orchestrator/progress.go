package orchestrator

// Progress is a count of successfully persisted execution steps, not elapsed
// time. A failed operation never reaches 100 percent.
type Progress struct {
	Percent        int             `json:"percent"`
	CompletedSteps int             `json:"completed_steps"`
	TotalSteps     int             `json:"total_steps"`
	CurrentStage   string          `json:"current_stage,omitempty"`
	Status         ExecutionStatus `json:"status"`
}

func (s ExecutionSnapshot) Progress() Progress {
	p := Progress{TotalSteps: len(s.Steps), Status: s.Status}
	for _, step := range s.Steps {
		if step.Status == StatusSucceeded {
			p.CompletedSteps++
		}
		if step.Status == StatusRunning || step.Status == StatusFailed {
			p.CurrentStage = step.Step.Command
		}
	}
	if p.TotalSteps > 0 {
		p.Percent = p.CompletedSteps * 100 / p.TotalSteps
	}
	if p.Percent == 100 && s.Status != ExecutionSucceeded {
		p.Percent = 99
	}
	return p
}
