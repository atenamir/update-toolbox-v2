package runtimeconfig

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
)

// Environment values are trusted operator configuration, never request input.
// JSON arrays keep argument boundaries intact without shell interpolation.
func applyCommandEnvironment(c *Config) error {
	if err := decodeEnvJSON("TOOLBOX_COMMANDS_JSON", &c.Commands); err != nil {
		return err
	}
	if err := decodeEnvJSON("TOOLBOX_WORKFLOWS_JSON", &c.Workflows); err != nil {
		return err
	}
	if err := decodeEnvJSON("TOOLBOX_VERSION_FILES_JSON", &c.VersionFiles); err != nil {
		return err
	}
	if err := decodeEnvJSON("TOOLBOX_SERVICES_JSON", &c.Services); err != nil {
		return err
	}
	if err := decodeEnvJSON("TOOLBOX_AFFECTED_COMPONENTS_JSON", &c.AffectedComponents); err != nil {
		return err
	}
	if err := decodeEnvJSON("TOOLBOX_PROTECTED_PATHS_JSON", &c.ProtectedPaths); err != nil {
		return err
	}
	if err := decodeEnvJSON("TOOLBOX_MIGRATION_APPROVALS_JSON", &c.MigrationApprovals); err != nil {
		return err
	}
	if err := decodeEnvJSON("TOOLBOX_INSTALLATION_ROOTS_JSON", &c.InstallationRoots); err != nil {
		return err
	}
	if err := decodeEnvJSON("TOOLBOX_ORGANIZATION_JSON", &c.Organization); err != nil {
		return err
	}
	for _, entry := range []struct {
		name  string
		value *bool
	}{
		{"TOOLBOX_STAGING_EXECUTION", &c.StagingExecution},
		{"TOOLBOX_STAGING_NATIVE_SERVICE_BACKUP", &c.StagingNativeServiceBackup},
		{"TOOLBOX_PRODUCTION_EXECUTION", &c.ProductionExecution},
		{"TOOLBOX_NATIVE_SERVICE_BACKUP", &c.NativeServiceBackup},
		{"TOOLBOX_REQUIRE_BUNDLE_SIGNATURE", &c.RequireBundleSignature},
		{"TOOLBOX_REQUIRE_DEPLOYMENT_CHECKS", &c.RequireDeploymentChecks},
		{"TOOLBOX_ALLOW_UNSIGNED_LAB", &c.AllowUnsignedLab},
	} {
		if raw, ok := os.LookupEnv(entry.name); ok {
			value, err := strconv.ParseBool(raw)
			if err != nil {
				return fmt.Errorf("%s must be a boolean", entry.name)
			}
			*entry.value = value
		}
	}
	return nil
}

func decodeEnvJSON[T any](name string, dest *T) error {
	raw, ok := os.LookupEnv(name)
	if !ok {
		return nil
	}
	if len(raw) > 1<<20 {
		return fmt.Errorf("%s exceeds 1 MiB", name)
	}
	d := json.NewDecoder(bytes.NewBufferString(raw))
	d.DisallowUnknownFields()
	var replacement T
	if err := d.Decode(&replacement); err != nil {
		return fmt.Errorf("%s contains invalid configuration JSON", name)
	}
	var extra any
	if err := d.Decode(&extra); !errors.Is(err, io.EOF) {
		return fmt.Errorf("%s must contain one JSON value", name)
	}
	*dest = replacement
	return nil
}
