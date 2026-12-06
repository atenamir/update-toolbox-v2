package runtimeconfig

import (
	"fmt"
	"strings"
)

// MigrationApproval is an operator-reviewed, exact release-pair allowlist of
// new schema object identities in the canonical MariaDB inventory format.
// It does not itself execute a DROP or prove migration provenance.
type MigrationApproval struct {
	FromVersion string   `json:"from_version"`
	ToVersion   string   `json:"to_version"`
	Objects     []string `json:"objects"`
}

func (c Config) validateMigrationApprovals() error {
	for name, a := range c.MigrationApprovals {
		if name != "baadbaan" && name != "technical" {
			return fmt.Errorf("unsupported migration approval component %q", name)
		}
		if strings.TrimSpace(a.FromVersion) == "" || strings.TrimSpace(a.ToVersion) == "" || a.FromVersion == a.ToVersion || len(a.Objects) == 0 || len(a.Objects) > 1024 {
			return fmt.Errorf("invalid release-bound migration approval for %q", name)
		}
		for i, s := range a.Objects {
			if s == "" || len(s) > 1024 || strings.ContainsAny(s, "\x00\r\n") || (i > 0 && a.Objects[i-1] >= s) {
				return fmt.Errorf("migration objects must be sorted, unique and bounded for %q", name)
			}
		}
	}
	return nil
}
