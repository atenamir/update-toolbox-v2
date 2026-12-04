package cmd

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/atenamir/update-toolbox-v2/internal/updatelog"
)

func TestLogsCommandRendersAPIStream(t *testing.T) {
	cmd := newLogsCmd()
	var out bytes.Buffer
	cmd.SetOut(&out)
	at := time.Date(2026, 12, 4, 17, 45, 0, 0, time.UTC)
	cmd.SetIn(strings.NewReader(updatelog.Line(at, "ERROR", "api-operation", "Update process failed") + "\n"))
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Update Toolbox V2", "2026-12-04 17:45:00 +0000", "ERROR", "Update process failed", "api-operation"} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("missing %q", want)
		}
	}
}
