package runtimeconfig

import (
	"errors"
)

type OrganizationConfig struct {
	DSNEnv string `json:"dsn_env"`
	// Tables must be in parent-before-child restore order, approved against the
	// deployed schema. Mutable is an explicit subset; shared V1 tables cannot
	// be mutable. A subset backup is not advertised as a full organization dump.
	Tables  []string `json:"tables"`
	Mutable []string `json:"mutable,omitempty"`
}

func (c Config) validateOrganization() error {
	o := c.Organization
	if o == nil {
		return nil
	}
	if !c.StagingExecution || c.Target.OS != "linux" || c.StateDir == "" || c.DurableBackupDir == "" {
		return errors.New("organization operations require explicit Linux staging and durable directories")
	}
	if !validPasswordEnv.MatchString(o.DSNEnv) || len(o.Tables) == 0 || len(o.Tables) > 256 {
		return errors.New("organization DSN environment and approved table scope required")
	}
	if _, ok := c.Services["baadbaan"]; !ok {
		return errors.New("Baadbaan database inventory required for organization operations")
	}
	return nil
}
