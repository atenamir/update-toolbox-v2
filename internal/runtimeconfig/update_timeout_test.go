package runtimeconfig

import (
	"testing"
	"time"
)

func TestUpdateTimeoutENV(t *testing.T) {
	t.Setenv("TOOLBOX_UPDATE_TIMEOUT_SECONDS", "7200")
	c, err := Load("")
	if err != nil || c.UpdateTimeout() != 2*time.Hour {
		t.Fatalf("timeout %v %v", c.UpdateTimeout(), err)
	}
	t.Setenv("TOOLBOX_UPDATE_TIMEOUT_SECONDS", "86401")
	if _, err := Load(""); err == nil {
		t.Fatal("unbounded timeout accepted")
	}
}
