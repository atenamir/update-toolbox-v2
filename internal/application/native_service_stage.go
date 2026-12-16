package application

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/atenamir/update-toolbox-v2/internal/dbbackup"
	"github.com/atenamir/update-toolbox-v2/internal/patch"
	"github.com/atenamir/update-toolbox-v2/internal/servicebackup"
	"github.com/atenamir/update-toolbox-v2/internal/workflow"
)

// Native SQL/storage snapshots and production code recovery run inside the
// same locked lifecycle. Deployment-specific service fences and storage
// installation remain explicit trusted command adapters.
func (r *stagingRunner) runConfiguredStage(ctx context.Context, name string, plan workflow.Plan) (resultErr error) {
	component := plan.Component
	if r.production && name == component+".rollback" && r.componentChanged(component) {
		defer func() {
			resultErr = errors.Join(resultErr, patch.RecoverPatchInPlaceWithPolicy(r.installationRoots[component], r.codeBackupPath(component), r.protectedPaths[component]))
		}()
		if component != "baadbaan" && component != "technical" {
			return nil
		}
	}
	if r.nativeConfig == nil || (plan.Component != "baadbaan" && plan.Component != "technical") {
		return workflow.Run(ctx, plan, nil)
	}
	cfg := *r.nativeConfig
	service, ok := cfg.Services[component]
	if !ok || r.operationID == "" {
		return errors.New("operation-bound native inventory required")
	}
	dir := filepath.Join(cfg.DurableBackupDir, r.operationID+"-"+component)
	switch name {
	case component + ".snapshot-backup":
		if err := r.checkNativeWriterFence(ctx, component); err != nil {
			return err
		}
		// Adapter captures application tree only; native Go captures SQL/storage.
		if err := workflow.Run(ctx, plan, nil); err != nil {
			return err
		}
		err := r.log.measure(component+" — Native database and storage backup", func() error {
			_, err := servicebackup.CreateFromHostDockerDurable(ctx, cfg, component, r.operationID, r.sources[component])
			return err
		})
		if err != nil {
			return errors.Join(err, workflow.ErrExternalExecutionUncertain)
		}
		return r.checkNativeWriterFence(ctx, component)
	case component + ".database-backup":
		_, err := servicebackup.VerifyOperationSnapshot(dir, r.operationID, component, r.sources[component], service.DatabaseName)
		return err
	case component + ".rollback":
		if err := r.checkNativeWriterFence(ctx, component); err != nil {
			return err
		}
		if _, err := servicebackup.VerifyOperationSnapshot(dir, r.operationID, component, r.sources[component], service.DatabaseName); err != nil {
			return err
		}
		var storage string
		err := r.log.measure(component+" — Verify and restore storage", func() error {
			var restoreErr error
			storage, restoreErr = servicebackup.RestoreStorageToCopy(ctx, dir)
			return restoreErr
		})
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
		if err := r.checkNativeWriterFence(ctx, component); err != nil {
			return err
		}
		if err := r.log.measure(component+" — Restore database and verify schema", func() error {
			var reconcile func(context.Context) error
			if schemaPlan, ok := r.commands[component+".schema-reconcile"]; ok {
				reconcile = func(ctx context.Context) error {
					if err := r.checkNativeWriterFence(ctx, component); err != nil {
						return err
					}
					if err := r.log.measure(component+" — Reconcile migration-created database objects", func() error { return workflow.Run(ctx, schemaPlan, nil) }); err != nil {
						return err
					}
					return r.checkNativeWriterFence(ctx, component)
				}
			}
			if r.strictDeployment {
				return servicebackup.RestoreDatabaseWithApprovedReconcile(ctx, cfg, component, r.operationID, r.sources[component], r.migrationApprovals[component].Objects, reconcile)
			}
			return servicebackup.RestoreDatabaseWithReconcile(ctx, cfg, component, r.operationID, r.sources[component], reconcile)
		}); err != nil {
			return err
		}
		if err := r.checkNativeWriterFence(ctx, component); err != nil {
			return err
		}
		return workflow.Run(ctx, restoredPlan, nil)
	default:
		return workflow.Run(ctx, plan, nil)
	}
}

// verifyCoordinatedNativeSnapshots validates every affected native snapshot
// before the first destructive action, and again before any compensation.
// This avoids restoring one database before discovering that another
// component's snapshot is missing or corrupt. The caller holds the lock
// and is responsible for fencing writers throughout both checks.
func (r *stagingRunner) verifyCoordinatedNativeSnapshots(ctx context.Context) error {
	if r.nativeConfig == nil {
		return nil
	}
	cfg := *r.nativeConfig
	for _, component := range r.entered {
		if component != "baadbaan" && component != "technical" {
			continue
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := r.checkNativeWriterFence(ctx, component); err != nil {
			return err
		}
		service, ok := cfg.Services[component]
		if !ok || r.operationID == "" || r.sources[component] == "" {
			return errors.New("operation-bound native inventory required")
		}
		dir := filepath.Join(cfg.DurableBackupDir, r.operationID+"-"+component)
		manifest, err := servicebackup.VerifyOperationSnapshot(dir, r.operationID, component, r.sources[component], service.DatabaseName)
		if err != nil {
			return fmt.Errorf("coordinated snapshot unavailable for %q: %w", component, err)
		}
		if manifest.DatabaseInventory == nil || manifest.DatabaseInventory.SchemaSHA256 == "" {
			return fmt.Errorf("schema-bound native snapshot required for %q", component)
		}
	}
	return nil
}

// A successful maintenance command does not prove that the external writer
// actually stopped. Native execution requires a separately configured
// deployment-specific, read-only fence probe. Failure is uncertain and
// forbids automatic compensation or traffic release.
func (r *stagingRunner) checkNativeWriterFence(ctx context.Context, component string) error {
	plan, ok := r.commands[component+".writer-fence-check"]
	if !ok {
		return errors.Join(errors.New("native writer fence verification is not configured"), workflow.ErrExternalExecutionUncertain)
	}
	if err := workflow.Run(ctx, plan, nil); err != nil {
		return errors.Join(fmt.Errorf("writer fence not established for %q: %w", component, err), workflow.ErrExternalExecutionUncertain)
	}
	return nil
}

func validateApprovedMigrationObjects(objects []string) error {
	return (dbbackup.Inventory{Objects: objects}).Validate()
}
