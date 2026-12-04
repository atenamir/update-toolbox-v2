// Package updatelog provides a human-readable operational log. The execution
// journal, not this presentation log, remains the recovery source of truth.
package updatelog

import (
	"fmt"
	"strings"
	"time"
)

const LegacyPath = "/var/www/html/baadbaan-docker/logs/supervisor/updatetoolbox.log"

// Line is deliberately constructed from trusted event labels and safe
// diagnostics. Never pass command arguments, raw output, SQL or secrets.
func Line(at time.Time, level, id, message string) string {
	if id == "" {
		id = "preflight"
	}
	return fmt.Sprintf("%s [%s] [%s] %s", at.Format("2006-01-02 15:04:05 -0700"), clean(level), clean(id), clean(message))
}

func clean(s string) string {
	return strings.Map(func(r rune) rune {
		if r < 32 || r == 127 || r == 0x2028 || r == 0x2029 {
			return ' '
		}
		return r
	}, s)
}

func Bar(percent int) string {
	percent = max(0, min(percent, 100))
	n := percent * 30 / 100
	return fmt.Sprintf("[%s%s] %3d%%", strings.Repeat("=", n), strings.Repeat("-", 30-n), percent)
}

// SplitLine decodes only our canonical presentation format. It preserves
// the timestamp including offset and leaves the message untouched.
func SplitLine(line string) (at, level, id, message string, ok bool) {
	const stampWidth = len("2006-01-02 15:04:05 -0700")
	if len(line) <= stampWidth || !strings.HasPrefix(line[stampWidth:], " [") {
		return
	}
	at = line[:stampWidth]
	if _, err := time.Parse("2006-01-02 15:04:05 -0700", at); err != nil {
		return
	}
	level, rest, found := strings.Cut(line[stampWidth+2:], "] [")
	if !found {
		return at, "", "", "", false
	}
	id, message, found = strings.Cut(rest, "] ")
	if !found {
		return at, "", "", "", false
	}
	switch level {
	case "INFO", "WARN", "ERROR", "SUCCESS":
		return at, level, clean(id), clean(message), true
	}
	return at, "", "", "", false
}
