package servicebackup

import (
	"context"
	"errors"
	"fmt"
	"os"
	"runtime"

	"github.com/atenamir/update-toolbox-v2/internal/dbbackup"
	"github.com/atenamir/update-toolbox-v2/internal/runtimeconfig"
)

// CreateFromHostDocker connects the real Docker Compose dump adapter to the
// existing SQL+storage/app snapshot engine. It does NOT stop service writes,
// apply patches, or restore a database. The caller must enforce a maintenance
// checkpoint before using this as a consistent backup.
func CreateFromHostDocker(ctx context.Context, cfg runtimeconfig.Config, component string) (string, error) {
	if ctx == nil {
		return "", errors.New("context required")
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if runtime.GOOS != "linux" {
		return "", errors.New("Docker Compose service backup requires Linux host")
	}
	if err := cfg.Validate(); err != nil {
		return "", fmt.Errorf("invalid host inventory: %w", err)
	}
	if err := runtimeconfig.Compatible(cfg.Target, runtimeconfig.DetectHost()); err != nil {
		return "", fmt.Errorf("configured deployment does not match local host: %w", err)
	}
	service, ok := cfg.Services[component]
	if !ok {
		return "", fmt.Errorf("no approved Docker inventory for %q", component)
	}
	password := os.Getenv(service.PasswordEnv)
	if password == "" {
		return "", fmt.Errorf("database credential environment variable %q is empty", service.PasswordEnv)
	}
	dump, err := dbbackup.Dump(ctx, dbbackup.Request{
		ComposeFile:     service.ComposeFile,
		DatabaseService: service.DatabaseService,
		Host:            service.DatabaseHost,
		Port:            service.DatabasePort,
		Database:        service.DatabaseName,
		Username:        service.DatabaseUser,
		Password:        password,
	})
	if err != nil {
		return "", fmt.Errorf("Docker database backup for %q: %w", component, err)
	}
	defer os.RemoveAll(dump.Directory)
	snapshot, err := Create(ctx, Request{
		Service:      component,
		StorageApp:   service.StorageApp,
		DatabaseDump: dump,
	})
	if err != nil {
		return "", fmt.Errorf("joint service backup for %q: %w", component, err)
	}
	return snapshot, nil
}
