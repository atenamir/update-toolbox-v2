package runtimeconfig

import (
	"testing"
	"time"
)

func TestR3Timeouts(t *testing.T) {
	t.Setenv("TOOLBOX_RECOVERY_TIMEOUT_SECONDS", "7200")
	t.Setenv("TOOLBOX_ORGANIZATION_TIMEOUT_SECONDS", "3600")
	c, err := Load("")
	if err != nil || c.RecoveryTimeout() != 2*time.Hour || c.OrganizationTimeout() != time.Hour {
		t.Fatal(c, err)
	}
	t.Setenv("TOOLBOX_RECOVERY_TIMEOUT_SECONDS", "86401")
	if _, err := Load(""); err == nil {
		t.Fatal("unbounded timeout accepted")
	}
}
