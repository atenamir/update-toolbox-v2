package application

import (
	"errors"
	"fmt"

	"github.com/atenamir/update-toolbox-v2/internal/orchestrator"
	"github.com/atenamir/update-toolbox-v2/internal/runtimeconfig"
)

type OperationRecord struct {
	OperationID string                         `json:"operation_id"`
	State       orchestrator.ExecutionSnapshot `json:"state"`
	Progress    orchestrator.Progress          `json:"progress"`
}

// CurrentOperation lets both CLI and HTTP read the same durable journal.
// Missing journals are returned as os.ErrNotExist, not as success.
func CurrentOperation(cfg runtimeconfig.Config) (OperationRecord, error) {
	if cfg.StateDir == "" {
		return OperationRecord{}, errors.New("state_dir must be configured")
	}
	j, err := orchestrator.OpenJournal(cfg.StateDir)
	if err != nil {
		return OperationRecord{}, fmt.Errorf("open operation state: %w", err)
	}
	id, state, err := j.Load()
	if err != nil {
		return OperationRecord{}, err
	}
	return OperationRecord{OperationID: id, State: state, Progress: state.Progress()}, nil
}

func CompletedOperation(cfg runtimeconfig.Config, id string) (OperationRecord, error) {
	if cfg.StateDir == "" {
		return OperationRecord{}, errors.New("state_dir must be configured")
	}
	j, err := orchestrator.OpenJournal(cfg.StateDir)
	if err != nil {
		return OperationRecord{}, fmt.Errorf("open operation state: %w", err)
	}
	state, err := j.LoadHistory(id)
	if err != nil {
		return OperationRecord{}, err
	}
	return OperationRecord{OperationID: id, State: state, Progress: state.Progress()}, nil
}
