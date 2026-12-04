package updatelog

import (
	"strings"
	"testing"
	"time"
)

func TestReadableLogAndBoundedProgress(t *testing.T) {
	line := Line(time.Unix(0, 0).UTC(), "INFO", "operation", "hello\nworld\x1b")
	if strings.ContainsAny(line, "\n\x1b") || !strings.Contains(line, "[INFO] [operation] hello world") {
		t.Fatal(line)
	}
	if !strings.HasSuffix(Bar(-1), "  0%") || !strings.HasSuffix(Bar(150), "100%") {
		t.Fatal("progress not bounded")
	}
}
