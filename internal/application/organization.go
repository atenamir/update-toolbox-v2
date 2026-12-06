package application

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"time"

	"github.com/atenamir/update-toolbox-v2/internal/orchestrator"
	"github.com/atenamir/update-toolbox-v2/internal/organization"
	"github.com/atenamir/update-toolbox-v2/internal/runtimeconfig"
	"github.com/atenamir/update-toolbox-v2/internal/selfupdate"
	"github.com/go-sql-driver/mysql"
)

type OrganizationProgress struct {
	OperationID    string `json:"operation_id"`
	OrganizationID uint64 `json:"organization_id"`
	Action         string `json:"action"`
	Status         string `json:"status"`
	BackupID       string `json:"backup_id,omitempty"`
	SafetyBackupID string `json:"safety_backup_id,omitempty"`
	Percent        int    `json:"percent"`
	TableCount     int    `json:"table_count"`
}

type organizationEnvelope struct {
	BackupID string          `json:"backup_id"`
	SHA256   string          `json:"sha256"`
	Data     json.RawMessage `json:"data"`
}

var organizationBackupID = regexp.MustCompile("^[0-9a-f]{32}$")

func organizationFile(id uint64, backupID string) string {
	return fmt.Sprintf("organization-%d-%s.json", id, backupID)
}

func organizationStatusFile(id uint64, action string) string {
	return fmt.Sprintf("organization-%d-%s-progress.json", id, action)
}

func checkOrganizationConfig(cfg runtimeconfig.Config) error {
	if runtime.GOOS != "linux" || !cfg.StagingExecution || cfg.Organization == nil {
		return errors.New("organization staging configuration required")
	}
	if err := cfg.Validate(); err != nil {
		return err
	}
	if err := runtimeconfig.Compatible(cfg.Target, runtimeconfig.DetectHost()); err != nil {
		return err
	}
	for _, p := range []string{cfg.StateDir, cfg.DurableBackupDir} {
		st, err := os.Lstat(p)
		if err != nil {
			return err
		}
		if !st.IsDir() || st.Mode().Perm()&0077 != 0 {
			return errors.New("organization state and backup directories must be private")
		}
	}
	return nil
}

func openOrganizationDB(cfg runtimeconfig.Config) (*sql.DB, error) {
	value := os.Getenv(cfg.Organization.DSNEnv)
	if value == "" {
		return nil, errors.New("organization DB credentials unavailable")
	}
	dsn, err := mysql.ParseDSN(value)
	if err != nil {
		return nil, errors.New("invalid organization DB configuration")
	}
	if dsn.DBName != cfg.Services["baadbaan"].DatabaseName || dsn.MultiStatements || dsn.InterpolateParams || dsn.AllowAllFiles || dsn.ParseTime {
		return nil, errors.New("unsafe organization DSN or unexpected database")
	}
	dsn.Timeout = 10 * time.Second
	dsn.ReadTimeout = 2 * time.Minute
	dsn.WriteTimeout = 2 * time.Minute
	connector, err := mysql.NewConnector(dsn)
	if err != nil {
		return nil, errors.New("organization database connector rejected")
	}
	db := sql.OpenDB(connector)
	db.SetMaxOpenConns(1)
	return db, nil
}

func saveOrganizationSnapshot(ctx context.Context, dir, backupID string, s organization.Snapshot) error {
	if !organizationBackupID.MatchString(backupID) {
		return errors.New("invalid organization backup ID")
	}
	name := organizationFile(s.OrganizationID, backupID)
	if _, err := os.Lstat(filepath.Join(dir, name)); !errors.Is(err, os.ErrNotExist) {
		return errors.New("organization backup already exists or unavailable")
	}
	raw, err := organization.EncodeContext(ctx, s)
	if err != nil {
		return err
	}
	sum := sha256.Sum256(raw)
	b, err := json.Marshal(organizationEnvelope{BackupID: backupID, SHA256: hex.EncodeToString(sum[:]), Data: raw})
	if err != nil {
		return err
	}
	return writeRecoveryFile(dir, name, b)
}

func loadOrganizationSnapshot(dir string, id uint64, backupID string, limit int64) (organization.Snapshot, error) {
	var s organization.Snapshot
	if !organizationBackupID.MatchString(backupID) {
		return s, errors.New("invalid organization backup ID")
	}
	b, err := readPrivateRecord(dir, organizationFile(id, backupID), limit+4096)
	if err != nil {
		return s, err
	}
	var env organizationEnvelope
	if err := strictRecordJSON(b, &env); err != nil {
		return s, err
	}
	sum := sha256.Sum256(env.Data)
	if env.BackupID != backupID || env.SHA256 != hex.EncodeToString(sum[:]) {
		return s, errors.New("organization backup checksum or identity mismatch")
	}
	if err := strictRecordJSON(env.Data, &s); err != nil {
		return s, err
	}
	if s.OrganizationID != id {
		return s, errors.New("organization backup belongs to a different tenant")
	}
	return s, nil
}

func saveOrganizationProgress(cfg runtimeconfig.Config, p OrganizationProgress) error {
	b, err := json.Marshal(p)
	if err != nil {
		return err
	}
	return writeRecoveryFile(cfg.StateDir, organizationStatusFile(p.OrganizationID, p.Action), b)
}

func OrganizationStatus(cfg runtimeconfig.Config, rawID, action string) (OrganizationProgress, error) {
	var p OrganizationProgress
	if err := checkOrganizationConfig(cfg); err != nil {
		return p, err
	}
	id, err := organization.ParseID(rawID)
	if err != nil {
		return p, err
	}
	if action != "backup" && action != "restore" {
		return p, errors.New("invalid organization operation")
	}
	b, err := readPrivateRecord(cfg.StateDir, organizationStatusFile(id, action), 4096)
	if err != nil {
		return p, err
	}
	if err := strictRecordJSON(b, &p); err != nil {
		return p, err
	}
	if p.OrganizationID != id || p.Action != action {
		return p, errors.New("organization progress identity mismatch")
	}
	return p, nil
}

// RunOrganization is the shared CLI/API boundary. It uses the update journal
// lock so a full update cannot overlap a tenant backup or restore.
func RunOrganization(ctx context.Context, cfg runtimeconfig.Config, rawID, action, backupID string) (p OrganizationProgress, resultErr error) {
	if ctx == nil {
		return p, errors.New("context required")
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
	if action != "backup" && action != "restore" {
		return p, errors.New("invalid organization operation")
	}
	if action == "restore" && !organizationBackupID.MatchString(backupID) {
		return p, errors.New("valid backup ID required")
	}
	if action == "backup" && backupID != "" {
		return p, errors.New("backup ID is generated by the server")
	}
	rules, mutable, err := organization.Select(cfg.Organization.Tables, cfg.Organization.Mutable)
	if err != nil {
		return p, err
	}
	if action == "restore" && len(mutable) == 0 {
		return p, errors.New("no approved restore tables")
	}
	j, err := orchestrator.OpenJournal(cfg.StateDir)
	if err != nil {
		return p, err
	}
	lock, err := j.Acquire()
	if err != nil {
		return p, err
	}
	retain := false
	defer func() {
		if retain {
			resultErr = errors.Join(resultErr, lock.RetainForRecovery())
		} else {
			resultErr = errors.Join(resultErr, lock.Release())
		}
	}()
	if err := selfupdate.CheckRunningBinary(); err != nil {
		return p, err
	}
	if _, state, err := j.Load(); err == nil {
		if state.Status != orchestrator.ExecutionSucceeded {
			return p, errors.New("unresolved update blocks organization operations")
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return p, err
	}
	for _, kind := range []string{"backup", "restore"} {
		prev, err := OrganizationStatus(cfg, strconv.FormatUint(id, 10), kind)
		if err == nil && (prev.Status == "running" || prev.Status == "uncertain") {
			return p, errors.New("previous organization operation requires offline reconciliation")
		}
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return p, err
		}
	}
	db, err := openOrganizationDB(cfg)
	if err != nil {
		return p, err
	}
	defer db.Close()
	op, err := orchestrator.NewOperationID()
	if err != nil {
		return p, err
	}
	p = OrganizationProgress{OperationID: op, OrganizationID: id, Action: action, Status: "running", TableCount: len(rules), BackupID: backupID}
	if action == "backup" {
		p.BackupID = op
	}
	if err := saveOrganizationProgress(cfg, p); err != nil {
		retain = true
		return p, err
	}
	defer func() {
		if resultErr == nil {
			p.Status = "completed"
			p.Percent = 100
		} else if errors.Is(resultErr, organization.ErrCommitUncertain) {
			p.Status = "uncertain"
			retain = true
		} else {
			p.Status = "failed"
		}
		if err := saveOrganizationProgress(cfg, p); err != nil {
			retain = true
			resultErr = errors.Join(resultErr, err)
		}
	}()
	database := cfg.Services["baadbaan"].DatabaseName
	maxBytes := cfg.Organization.MaxSnapshotMiB << 20
	if maxBytes == 0 {
		maxBytes = organization.MaxSnapshotBytes
	}
	ctx, err = organization.WithLimits(ctx, maxBytes, cfg.Organization.MaxRows)
	if err != nil {
		return p, err
	}
	if action == "backup" {
		s, err := organization.Backup(ctx, db, database, id, rules)
		if err != nil {
			return p, err
		}
		return p, saveOrganizationSnapshot(ctx, cfg.DurableBackupDir, p.BackupID, s)
	}
	s, err := loadOrganizationSnapshot(cfg.DurableBackupDir, id, backupID, int64(maxBytes))
	if err != nil {
		return p, err
	}
	err = organization.Restore(ctx, db, database, id, rules, mutable, s, func(before organization.Snapshot) error {
		p.SafetyBackupID = op
		if err := saveOrganizationSnapshot(ctx, cfg.DurableBackupDir, op, before); err != nil {
			return err
		}
		return saveOrganizationProgress(cfg, p)
	})
	return p, err
}
