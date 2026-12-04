package application

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/atenamir/update-toolbox-v2/internal/runtimeconfig"
)

func TestPlanWorkflowUsesSharedNoDowngradePreflight(t *testing.T) {
	bundle := testBundle(t)
	versionPath := filepath.Join(t.TempDir(), "version.txt")
	if err := os.WriteFile(versionPath, []byte("v1.0.0\n"), 0600); err != nil {
		t.Fatal(err)
	}
	cfg := runtimeconfig.Default()
	cfg.Target = runtimeconfig.Target{OS: "linux", Arch: "amd64", Family: "debian"}
	cfg.BackupDir = "/tmp"
	cfg.Commands = map[string]runtimeconfig.Command{
		"baadbaan.clear": {Executable: "/usr/bin/docker", Args: []string{"compose", "ps"}},
	}
	cfg.Workflows = map[string][]string{"baadbaan": {"baadbaan.clear"}}
	svc := Service{Host: func() runtimeconfig.Host {
		return runtimeconfig.Host{OS: "linux", Arch: "amd64", Family: "debian", Distro: "ubuntu"}
	}}
	req := WorkflowPlanRequest{
		Component: "baadbaan",
		Preflight: PreflightRequest{BundlePath: bundle, VersionFiles: map[string]string{"baadbaan": versionPath}},
	}
	plan, err := svc.PlanWorkflow(context.Background(), cfg, req)
	if err != nil {
		t.Fatal(err)
	}
	if !plan.Preflight.Allowed || len(plan.Commands.Steps) != 1 || plan.Commands.Steps[0].Name != "baadbaan.clear" {
		t.Fatalf("unexpected plan %+v", plan)
	}
	if plan.V1Coverage.Complete || len(plan.V1Coverage.Missing) == 0 {
		t.Fatalf("single configured command falsely passes full V1 parity: %+v", plan.V1Coverage)
	}
	if err := os.WriteFile(versionPath, []byte("v1.1.0\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.PlanWorkflow(context.Background(), cfg, req); err == nil {
		t.Fatal("workflow planner must fail closed on installed version mismatch")
	}
}
