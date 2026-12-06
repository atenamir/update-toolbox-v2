package application

import (
	"errors"
	"fmt"
	"os"
	"regexp"
	"strconv"

	"github.com/atenamir/update-toolbox-v2/internal/orchestrator"
	"github.com/atenamir/update-toolbox-v2/internal/runtimeconfig"
)

var organizationProgressName = regexp.MustCompile("^organization-([1-9][0-9]*)-(backup|restore)-progress[.]json$")

// CheckUnresolvedOrganization must run under the shared operation lock.
// An offline stale-lock clearance must not accidentally unblock a tenant
// whose database commit outcome has not yet been established.
func CheckUnresolvedOrganization(cfg runtimeconfig.Config) error {
	entries, err := os.ReadDir(cfg.StateDir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		parts := organizationProgressName.FindStringSubmatch(entry.Name())
		if len(parts) == 0 {
			continue
		}
		id, err := strconv.ParseUint(parts[1], 10, 64)
		if err != nil {
			return err
		}
		b, err := readPrivateRecord(cfg.StateDir, entry.Name(), 4096)
		if err != nil {
			return err
		}
		var p OrganizationProgress
		if err := strictRecordJSON(b, &p); err != nil {
			return err
		}
		if p.OrganizationID != id || p.Action != parts[2] || !orchestrator.ValidOperationID(p.OperationID) {
			return errors.New("invalid organization progress identity")
		}
		switch p.Status {
		case "running", "uncertain":
			return fmt.Errorf("organization operation %s requires offline reconciliation", p.OperationID)
		case "completed", "failed":
		default:
			return errors.New("invalid organization progress state")
		}
	}
	return nil
}
