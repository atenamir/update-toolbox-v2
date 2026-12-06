package application

import (
	"github.com/atenamir/update-toolbox-v2/internal/orchestrator"
	"github.com/atenamir/update-toolbox-v2/internal/runtimeconfig"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestUnresolvedTenantBlocksOtherOperationsAfterUnlock(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("durable Linux receipt fixture")
	}
	cfg := runtimeconfig.Default()
	cfg.StateDir = t.TempDir()
	id, err := orchestrator.NewOperationID()
	if err != nil {
		t.Fatal(err)
	}
	p := OrganizationProgress{OperationID: id, OrganizationID: 9, Action: "restore", Status: "uncertain"}
	if err := saveOrganizationProgress(cfg, p); err != nil {
		t.Fatal(err)
	}
	if err := CheckUnresolvedOrganization(cfg); err == nil {
		t.Fatal("unresolved tenant did not fence new operations")
	}
	p.Status = "failed"
	if err := saveOrganizationProgress(cfg, p); err != nil {
		t.Fatal(err)
	}
	if err := CheckUnresolvedOrganization(cfg); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfg.StateDir, organizationStatusFile(9, "restore")), []byte("broken"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := CheckUnresolvedOrganization(cfg); err == nil {
		t.Fatal("corrupt tenant progress accepted")
	}
}
