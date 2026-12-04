package cmd

import (
	"bytes"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/atenamir/update-toolbox-v2/internal/updatelog"
)

func TestUpdateTableFramingAndTimestamps(t *testing.T) {
	var b bytes.Buffer
	display := newUpdateTable(&b)
	at := time.Date(2026, 12, 4, 17, 41, 13, 0, time.FixedZone("server", 12600))
	messages := []struct{ level, message string }{
		{"INFO", "================ Update Toolbox V2 ================"},
		{"INFO", "Patch extracting ..."},
		{"INFO", "baadbaan — Get backup and verify integrity ..."},
		{"INFO", updatelog.Bar(30)},
		{"ERROR", "You are already using this version."},
		{"WARN", strings.Repeat("long diagnostic ", 10)},
		{"SUCCESS", "Update process succeeded (42s)"},
	}
	for _, m := range messages {
		display.WriteLine(updatelog.Line(at, m.level, "test-operation", m.message))
	}
	display.Close()
	got := b.String()
	if strings.Contains(got, "\x1b") {
		t.Fatal("redirected output contains ANSI")
	}
	for _, want := range []string{"Update Toolbox V2", "2026-12-04 17:41:13 +0330", "Date & time (server TZ)", "30%", "You are already using this version.", "Update process succeeded"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q", want)
		}
	}
	lines := strings.Split(strings.TrimSuffix(got, "\n"), "\n")
	for _, line := range lines {
		if utf8.RuneCountInString(line) != dateWidth+levelWidth+eventWidth+10 {
			t.Fatalf("misaligned row: %q", line)
		}
	}
	if !strings.HasPrefix(lines[0], "+") || !strings.HasPrefix(lines[len(lines)-1], "+") {
		t.Fatal("unclosed frame")
	}
}

func TestNarrowSupportTable(t *testing.T) {
	var b bytes.Buffer
	display := newUpdateTable(&b)
	display.fit(80)
	display.WriteLine(updatelog.Line(time.Now(), "INFO", "test", strings.Repeat("long message ", 12)))
	display.Close()
	for _, line := range strings.Split(strings.TrimSpace(b.String()), "\n") {
		if utf8.RuneCountInString(line) > 80 {
			t.Fatalf("too wide: %s", line)
		}
	}
	b.Reset()
	display = newUpdateTable(&b)
	display.fit(40)
	display.WriteLine(updatelog.Line(time.Now(), "ERROR", "test", "failed"))
	if !strings.Contains(b.String(), "[ERROR] failed") {
		t.Fatal("compact log missing")
	}
}
