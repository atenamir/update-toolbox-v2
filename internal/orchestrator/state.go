package orchestrator

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
)

// StepStatus represents the execution state of one step.
type StepStatus string

const (
	StatusPending   StepStatus = "pending"
	StatusRunning   StepStatus = "running"
	StatusSucceeded StepStatus = "succeeded"
	StatusFailed    StepStatus = "failed"
)

// ExecutionStatus represents the overall update state.
type ExecutionStatus string

const (
	ExecutionPending   ExecutionStatus = "pending"
	ExecutionRunning   ExecutionStatus = "running"
	ExecutionSucceeded ExecutionStatus = "succeeded"
	ExecutionFailed    ExecutionStatus = "failed"
	ExecutionCancelled ExecutionStatus = "cancelled"
)

type StepState struct {
	Step       Step       `json:"step"`
	Status     StepStatus `json:"status"`
	StartedAt  *time.Time `json:"started_at,omitempty"`
	FinishedAt *time.Time `json:"finished_at,omitempty"`
	Error      string     `json:"error,omitempty"`
}

type ExecutionSnapshot struct {
	FromVersion string          `json:"from_version"`
	ToVersion   string          `json:"to_version"`
	Status      ExecutionStatus `json:"status"`
	Steps       []StepState     `json:"steps"`
}

// StateManager is an in-memory execution state machine.
//
// It does not run update commands or persist state.
// A mutex protects it from concurrent callers.
type StateManager struct {
	mu sync.Mutex

	fromVersion string
	toVersion   string
	steps       []StepState
	status      ExecutionStatus
}

// NewStateManager initializes all steps as pending.
func NewStateManager(
	plan ExecutionPlan,
) (*StateManager, error) {
	if strings.TrimSpace(plan.FromVersion) == "" ||
		strings.TrimSpace(plan.ToVersion) == "" ||
		plan.FromVersion == plan.ToVersion {
		return nil, errors.New("invalid execution versions")
	}

	if len(plan.Steps) == 0 {
		return nil, errors.New("execution plan has no steps")
	}

	manager := &StateManager{
		fromVersion: plan.FromVersion,
		toVersion:   plan.ToVersion,
		status:      ExecutionPending,
		steps:       make([]StepState, len(plan.Steps)),
	}

	for i, step := range plan.Steps {
		if step.Number != i+1 {
			return nil, fmt.Errorf(
				"invalid step number at index %d: got %d",
				i, step.Number,
			)
		}

		if strings.TrimSpace(step.Component) == "" {
			return nil, fmt.Errorf(
				"step %d has no component",
				step.Number,
			)
		}

		switch step.Action {
		case ActionPreflight,
			ActionBackup,
			ActionApply,
			ActionVerify,
			ActionDockerDown:
			// Supported action.
		default:
			return nil, fmt.Errorf(
				"unsupported action %q at step %d",
				step.Action, step.Number,
			)
		}

		manager.steps[i] = StepState{
			Step:   step,
			Status: StatusPending,
		}
	}

	return manager, nil
}

// StartStep transitions the next pending step to running.
// It rejects out-of-order execution and execution after failure.
func (m *StateManager) StartStep(number int) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.status == ExecutionFailed || m.status == ExecutionCancelled {
		return errors.New("execution has already failed")
	}

	if m.status == ExecutionSucceeded {
		return errors.New("execution has already completed")
	}

	index, err := m.stepIndex(number)
	if err != nil {
		return err
	}

	if m.steps[index].Status != StatusPending {
		return fmt.Errorf(
			"step %d is not pending",
			number,
		)
	}

	for i := 0; i < index; i++ {
		if m.steps[i].Status != StatusSucceeded {
			return fmt.Errorf(
				"step %d cannot start before step %d succeeds",
				number,
				i+1,
			)
		}
	}

	now := time.Now().UTC()

	m.steps[index].Status = StatusRunning
	m.steps[index].StartedAt = &now
	m.status = ExecutionRunning

	return nil
}

// SucceedStep completes a currently running step.
func (m *StateManager) SucceedStep(number int) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	index, err := m.stepIndex(number)
	if err != nil {
		return err
	}

	if m.steps[index].Status != StatusRunning {
		return fmt.Errorf(
			"step %d is not running",
			number,
		)
	}

	now := time.Now().UTC()

	m.steps[index].Status = StatusSucceeded
	m.steps[index].FinishedAt = &now

	if index == len(m.steps)-1 {
		m.status = ExecutionSucceeded
	}

	return nil
}

// FailStep records an error and stops further execution.
func (m *StateManager) FailStep(
	number int,
	cause error,
) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if cause == nil ||
		strings.TrimSpace(cause.Error()) == "" {
		return errors.New("a nonempty failure reason is required")
	}

	index, err := m.stepIndex(number)
	if err != nil {
		return err
	}

	if m.steps[index].Status != StatusRunning {
		return fmt.Errorf(
			"step %d is not running",
			number,
		)
	}

	now := time.Now().UTC()

	m.steps[index].Status = StatusFailed
	m.steps[index].FinishedAt = &now
	m.steps[index].Error = cause.Error()

	m.status = ExecutionFailed

	return nil
}

// CancelBetweenSteps records cancellation without pretending an unstarted
// command executed. A cancellation inside a command is still a failed step.
func (m *StateManager) CancelBetweenSteps() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.status != ExecutionPending && m.status != ExecutionRunning {
		return errors.New("operation cannot be cancelled")
	}
	for _, s := range m.steps {
		if s.Status == StatusRunning {
			return errors.New("active step must record its own outcome")
		}
	}
	m.status = ExecutionCancelled
	return nil
}

// Snapshot returns a detached copy of the current state.
func (m *StateManager) Snapshot() ExecutionSnapshot {
	m.mu.Lock()
	defer m.mu.Unlock()

	snapshot := ExecutionSnapshot{
		FromVersion: m.fromVersion,
		ToVersion:   m.toVersion,
		Status:      m.status,
		Steps:       make([]StepState, len(m.steps)),
	}

	for i, step := range m.steps {
		snapshot.Steps[i] = step

		if step.StartedAt != nil {
			started := *step.StartedAt
			snapshot.Steps[i].StartedAt = &started
		}

		if step.FinishedAt != nil {
			finished := *step.FinishedAt
			snapshot.Steps[i].FinishedAt = &finished
		}
	}

	return snapshot
}

// stepIndex must only be called while holding m.mu.
func (m *StateManager) stepIndex(
	number int,
) (int, error) {
	if number < 1 || number > len(m.steps) {
		return 0, fmt.Errorf(
			"invalid step number %d",
			number,
		)
	}

	return number - 1, nil
}
