package workflow

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestTimeoutTerminatesChildHoldingOutput(t *testing.T) {
	plan := Plan{Component: "baadbaan", Steps: []Step{
		{Name: "timeout", Executable: "/bin/sh", Args: []string{"-c", "sleep 30 & wait"}, TimeoutSeconds: 1},
	}}
	start := time.Now()
	err := Run(context.Background(), plan, nil)
	if err == nil || !strings.Contains(err.Error(), "timed out") {
		t.Fatalf("expected timeout, got %v", err)
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("subprocess held pipes open after cancellation: %s", elapsed)
	}
}
