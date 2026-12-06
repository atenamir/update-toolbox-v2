package servicebackup

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"

	"github.com/atenamir/update-toolbox-v2/internal/dbbackup"
	"github.com/atenamir/update-toolbox-v2/internal/runtimeconfig"
)

// CreateFromHostDocker connects the real Docker Compose dump adapter to the
// existing SQL+storage/app snapshot engine. It does NOT stop service writes,
// apply patches, or restore a database. The caller must enforce a maintenance
// checkpoint before using this as a consistent backup.
func CreateFromHostDocker(ctx context.Context, cfg runtimeconfig.Config, component string) (string, error) {
	return createHostSnapshot(ctx, cfg, component, "", "")
}

// CreateFromHostDockerDurable uses the same V1-inspired database and storage
// backup adapter but publishes into an operation-bound persistent workspace.
func CreateFromHostDockerDurable(ctx context.Context, cfg runtimeconfig.Config, component, operationID, sourceVersion string) (string, error) {
	if cfg.DurableBackupDir == "" || !snapshotID.MatchString(operationID) {
		return "", errors.New("durable backup directory and valid operation ID required")
	}
	return createHostSnapshot(ctx, cfg, component, operationID, sourceVersion)
}

func hostRequest(ctx context.Context, cfg runtimeconfig.Config, component string) (runtimeconfig.ServiceInventory, dbbackup.Request, error) {
	if ctx == nil {
		return runtimeconfig.ServiceInventory{}, dbbackup.Request{}, errors.New("context required")
	}
	if err := ctx.Err(); err != nil {
		return runtimeconfig.ServiceInventory{}, dbbackup.Request{}, err
	}
	if runtime.GOOS != "linux" {
		return runtimeconfig.ServiceInventory{}, dbbackup.Request{}, errors.New("Docker Compose service backup requires Linux host")
	}
	if err := cfg.Validate(); err != nil {
		return runtimeconfig.ServiceInventory{}, dbbackup.Request{}, fmt.Errorf("invalid host inventory: %w", err)
	}
	if err := runtimeconfig.Compatible(cfg.Target, runtimeconfig.DetectHost()); err != nil {
		return runtimeconfig.ServiceInventory{}, dbbackup.Request{}, fmt.Errorf("configured deployment does not match local host: %w", err)
	}
	service, ok := cfg.Services[component]
	if !ok {
		return runtimeconfig.ServiceInventory{}, dbbackup.Request{}, fmt.Errorf("no approved Docker inventory for %q", component)
	}
	password := os.Getenv(service.PasswordEnv)
	if password == "" {
		return runtimeconfig.ServiceInventory{}, dbbackup.Request{}, fmt.Errorf("database credential environment variable %q is empty", service.PasswordEnv)
	}
	return service, dbbackup.Request{
		ComposeFile:     service.ComposeFile,
		DatabaseService: service.DatabaseService,
		Host:            service.DatabaseHost,
		Port:            service.DatabasePort,
		Database:        service.DatabaseName,
		Username:        service.DatabaseUser,
		Password:        password,
	}, nil
}

func createHostSnapshot(ctx context.Context, cfg runtimeconfig.Config, component, operationID, sourceVersion string) (string, error) {
	service, request, err := hostRequest(ctx, cfg, component)
	if err != nil {
		return "", err
	}
	var inventory *dbbackup.Inventory
	if operationID != "" {
		before, err := dbbackup.CaptureInventory(ctx, request)
		if err != nil {
			return "", err
		}
		inventory = &before
	}
	dump, err := dbbackup.Dump(ctx, request)
	if err != nil {
		return "", fmt.Errorf("Docker database backup for %q: %w", component, err)
	}
	defer os.RemoveAll(dump.Directory)
	if inventory != nil {
		after, err := dbbackup.CaptureInventory(ctx, request)
		if err != nil {
			return "", err
		}
		if err := inventory.CheckEqual(after); err != nil {
			return "", fmt.Errorf("schema inventory changed during backup: %w", err)
		}
	}
	r := Request{Service: component, StorageApp: service.StorageApp, DatabaseDump: dump, DatabaseInventory: inventory}
	if operationID != "" {
		return CreateDurable(ctx, r, cfg.DurableBackupDir, operationID, sourceVersion)
	}
	return Create(ctx, r)
}

// RestoreDatabaseFromOperation imports only the SQL belonging to the exact
// approved operation, service and configured database. The orchestrator must
// establish write isolation and perform schema/health reconciliation.
func RestoreDatabaseFromOperation(ctx context.Context, cfg runtimeconfig.Config, component, operationID, sourceVersion string) error {
	return RestoreDatabaseWithReconcile(ctx, cfg, component, operationID, sourceVersion, nil)
}

func RestoreDatabaseWithReconcile(ctx context.Context, cfg runtimeconfig.Config, component, operationID, sourceVersion string, reconcile func(context.Context) error) error {
	return restoreDatabase(ctx, cfg, component, operationID, sourceVersion, nil, false, reconcile)
}
func RestoreDatabaseWithApprovedReconcile(ctx context.Context, cfg runtimeconfig.Config, component, operationID, sourceVersion string, approved []string, reconcile func(context.Context) error) error {
	return restoreDatabase(ctx, cfg, component, operationID, sourceVersion, approved, true, reconcile)
}
func restoreDatabase(ctx context.Context, cfg runtimeconfig.Config, component, operationID, sourceVersion string, approved []string, strict bool, reconcile func(context.Context) error) error {
	if cfg.DurableBackupDir == "" || !snapshotID.MatchString(operationID) {
		return errors.New("approved durable backup and operation required")
	}
	_, request, err := hostRequest(ctx, cfg, component)
	if err != nil {
		return err
	}
	dir := filepath.Join(cfg.DurableBackupDir, operationID+"-"+component)
	manifest, err := VerifyOperationSnapshot(dir, operationID, component, sourceVersion, request.Database)
	if err != nil {
		return err
	}
	if manifest.DatabaseInventory == nil || manifest.DatabaseInventory.SchemaSHA256 == "" {
		return errors.New("operation snapshot lacks schema-bound database inventory; offline reconciliation required")
	}
	before, err := dbbackup.CaptureInventory(ctx, request)
	if err != nil {
		return err
	}
	if err := manifest.DatabaseInventory.CheckNoUnexpectedObjects(before); err != nil {
		if !errors.Is(err, dbbackup.ErrUnexpectedObjects) || reconcile == nil {
			return err
		}
		if strict {
			if err := manifest.DatabaseInventory.CheckApprovedUnexpectedObjects(before, approved); err != nil {
				return err
			}
		}
		if err := reconcile(ctx); err != nil {
			return err
		}
		current, err := dbbackup.CaptureInventory(ctx, request)
		if err != nil {
			return err
		}
		if err := manifest.DatabaseInventory.CheckNoUnexpectedObjects(current); err != nil {
			return err
		}
	}
	for _, entry := range manifest.Files {
		if entry.Path == "database.sql" {
			if err := dbbackup.ImportApprovedSQL(ctx, request, dbbackup.Result{Directory: dir, SQLPath: filepath.Join(dir, entry.Path), SHA256: entry.SHA256, Size: entry.Size, Database: request.Database}); err != nil {
				return err
			}
			after, err := dbbackup.CaptureInventory(ctx, request)
			if err != nil {
				return err
			}
			return manifest.DatabaseInventory.CheckEqual(after)
		}
	}
	return errors.New("database snapshot missing")
}
