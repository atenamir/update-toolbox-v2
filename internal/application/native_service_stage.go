package application

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/atenamir/update-toolbox-v2/internal/servicebackup"
	"github.com/atenamir/update-toolbox-v2/internal/workflow"
)

// Native SQL/storage snapshots run inside the same locked update lifecycle.
// The remaining file-tree replacement and service fencing are still staging
// adapters; this is not a production deployment adapter.
func (r *stagingRunner) runConfiguredStage(ctx context.Context, name string, plan workflow.Plan) error {
	if r.nativeConfig == nil || (plan.Component != "baadbaan" && plan.Component != "technical") {
		return workflow.Run(ctx, plan, nil)
	}
	cfg := *r.nativeConfig
	component := plan.Component
	service, ok := cfg.Services[component]
	if !ok || r.operationID == "" {
		return errors.New("operation-bound native inventory required")
	}
	dir := filepath.Join(cfg.DurableBackupDir, r.operationID+"-"+component)
	switch name {
	case component + ".snapshot-backup":
		// Adapter captures application tree only; native Go captures SQL/storage.
		if err := workflow.Run(ctx, plan, nil); err != nil {
			return err
		}
		_, err := servicebackup.CreateFromHostDockerDurable(ctx, cfg, component, r.operationID, r.sources[component])
		if err != nil {
			return errors.Join(err, workflow.ErrExternalExecutionUncertain)
		}
		return nil
	case component + ".database-backup":
		_, err := servicebackup.VerifyOperationSnapshot(dir, r.operationID, component, r.sources[component], service.DatabaseName)
		return err
	case component + ".rollback":
		if _, err := servicebackup.VerifyOperationSnapshot(dir, r.operationID, component, r.sources[component], service.DatabaseName); err != nil {
			return err
		}
		storage, err := servicebackup.RestoreStorageToCopy(ctx, dir)
		if err != nil {
			return err
		}
		defer os.RemoveAll(filepath.Dir(filepath.Dir(storage)))
		// Do not mutate the database unless the storage snapshot is also valid.
		// Only the approved staging adapter may install this verified private tree.
		restoredPlan := workflow.Plan{Component: component, Steps: append([]workflow.Step(nil), plan.Steps...)}
		found := false
		for i := range restoredPlan.Steps {
			restoredPlan.Steps[i].Args = append([]string(nil), restoredPlan.Steps[i].Args...)
			for j, arg := range restoredPlan.Steps[i].Args {
				if arg == "{verified_storage}" {
					restoredPlan.Steps[i].Args[j] = storage
					found = true
				}
			}
		}
		if !found {
			return fmt.Errorf("native rollback adapter for %q must consume verified storage", component)
		}
		if err := servicebackup.RestoreDatabaseFromOperation(ctx, cfg, component, r.operationID, r.sources[component]); err != nil {
			return err
		}
		return workflow.Run(ctx, restoredPlan, nil)
	default:
		return workflow.Run(ctx, plan, nil)
	}
}
