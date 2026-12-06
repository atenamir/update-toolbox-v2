package runtimeconfig

import (
	"strings"
	"testing"
)

func TestDeploymentAcceptanceRequiresSignedStaging(t *testing.T) {
	c := Default()
	c.Target = Target{OS: "linux", Arch: "amd64"}
	c.BackupDir = "/tmp"
	c.RequireDeploymentChecks = true
	if c.Validate() == nil {
		t.Fatal("unsigned deployment accepted")
	}
	c.StagingExecution = true
	c.RequireBundleSignature = true
	c.BundlePublicKey = strings.Repeat("a", 64)
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	c.InstallationRoots = map[string]string{"baadbaan": "/"}
	if c.Validate() == nil {
		t.Fatal("root filesystem accepted as installation")
	}
}
