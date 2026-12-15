package application

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"reflect"
	"strconv"

	"github.com/atenamir/update-toolbox-v2/internal/orchestrator"
	"github.com/atenamir/update-toolbox-v2/internal/organization"
	"github.com/atenamir/update-toolbox-v2/internal/runtimeconfig"
)

// ReconcileOrganization verifies the exact unresolved attempt without issuing
// DML. The operator must independently fence all writers, stop the former
// owner and clear its verified stale lock before invoking this command.
// Any state other than an exact verified snapshot stays unresolved.
func ReconcileOrganization(ctx context.Context, cfg runtimeconfig.Config, rawID, action, operationID string) (p OrganizationProgress, resultErr error) {
	if ctx == nil || !orchestrator.ValidOperationID(operationID) {
		return p, errors.New("exact operation ID required")
	}
	if err := checkOrganizationConfig(cfg); err != nil {
		return p, err
	}
	ctx, cancel := context.WithTimeout(ctx, cfg.OrganizationTimeout())
	defer cancel()
	id, err := organization.ParseID(rawID)
	if err != nil {
		return p, err
	}
	j, err := orchestrator.OpenJournal(cfg.StateDir)
	if err != nil {
		return p, err
	}
	lock, err := j.AcquireOrganization(operationID)
	if err != nil {
		return p, err
	}
	defer func() { resultErr = errors.Join(resultErr, lock.Release()) }()
	if _, s, err := j.Load(); err == nil && s.Status != orchestrator.ExecutionSucceeded {
		return p, errors.New("unresolved full update blocks tenant reconciliation")
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return p, err
	}
	p, err = OrganizationStatus(cfg, strconv.FormatUint(id, 10), action)
	if err != nil {
		return p, err
	}
	if p.OperationID != operationID || (p.Status != "running" && p.Status != "uncertain") {
		return p, errors.New("exact unresolved organization operation required")
	}
	original := p
	maxBytes := cfg.Organization.MaxSnapshotMiB << 20
	if maxBytes == 0 {
		maxBytes = organization.MaxSnapshotBytes
	}
	ctx, err = organization.WithLimits(ctx, maxBytes, cfg.Organization.MaxRows)
	if err != nil {
		return p, err
	}
	rules, _, err := organization.Select(cfg.Organization.Tables, cfg.Organization.Mutable)
	if err != nil {
		return p, err
	}
	database := cfg.Services["baadbaan"].DatabaseName
	want, err := loadOrganizationSnapshot(cfg.DurableBackupDir, id, p.BackupID, int64(maxBytes))
	outcome := ""
	if action == "backup" {
		if errors.Is(err, os.ErrNotExist) {
			outcome = "backup-not-published"
		} else if err != nil {
			return p, err
		} else {
			if want.Database != database || want.Format != 1 || len(want.Tables) != len(rules) {
				return p, errors.New("backup scope changed")
			}
			for i, r := range rules {
				if want.Tables[i].Name != r.Table {
					return p, errors.New("backup scope changed")
				}
			}
			outcome = "backup-verified"
		}
	} else {
		if err != nil {
			return p, err
		}
		if p.SafetyBackupID == "" {
			return p, errors.New("missing safety backup; manual reconciliation required")
		}
		before, err := loadOrganizationSnapshot(cfg.DurableBackupDir, id, p.SafetyBackupID, int64(maxBytes))
		if err != nil {
			return p, err
		}
		db, err := openOrganizationDB(cfg)
		if err != nil {
			return p, err
		}
		defer db.Close()
		actual, err := organization.Backup(ctx, db, database, id, rules)
		if err != nil {
			return p, err
		}
		outcome, err = organizationRecoveryOutcome(actual, want, before)
		if err != nil {
			return p, err
		}
	}
	if outcome == "target-verified" || outcome == "backup-verified" {
		p.Status = "completed"
		p.Percent = 100
	} else {
		p.Status = "failed"
		p.Percent = 0
	}
	receipt, err := json.Marshal(struct {
		Original OrganizationProgress `json:"original"`
		Resolved OrganizationProgress `json:"resolved"`
		Outcome  string               `json:"outcome"`
	}{original, p, outcome})
	if err != nil {
		return original, err
	}
	// Publish evidence before releasing the unresolved progress record.
	if err := writeRecoveryFile(cfg.StateDir, "organization-reconciliation-"+operationID+".json", receipt); err != nil {
		return original, err
	}
	if err := saveOrganizationProgress(cfg, p); err != nil {
		return original, err
	}
	return p, nil
}
func organizationRecoveryOutcome(actual, want, before organization.Snapshot) (string, error) {
	if reflect.DeepEqual(actual, want) {
		return "target-verified", nil
	}
	if reflect.DeepEqual(actual, before) {
		return "safety-snapshot-verified", nil
	}
	return "", fmt.Errorf("tenant data differs from both snapshots; no automatic reconciliation")
}
