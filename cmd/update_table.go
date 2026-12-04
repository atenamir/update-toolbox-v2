package cmd

import (
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"github.com/atenamir/update-toolbox-v2/internal/updatelog"
)

// updateTable streams a framed support view without holding the entire update
// in memory, clearing the screen, or changing the machine-readable output.
type updateTable struct {
	w            io.Writer
	color        bool
	started      bool
	showID       bool
	eventColumns int
	compact      bool
}

const (
	dateWidth  = 25
	levelWidth = 7
	eventWidth = 60
)

func newUpdateTable(w io.Writer) *updateTable {
	t := &updateTable{w: w, eventColumns: eventWidth}
	if f, ok := w.(*os.File); ok {
		if info, err := f.Stat(); err == nil && info.Mode()&os.ModeCharDevice != 0 {
			width := terminalColumns(f)
			if width == 0 {
				width, _ = strconv.Atoi(os.Getenv("COLUMNS"))
			}
			if width > 0 {
				t.fit(width)
			}
		}
	}
	if f, ok := w.(*os.File); ok && os.Getenv("TERM") != "dumb" {
		if _, noColor := os.LookupEnv("NO_COLOR"); !noColor {
			if info, err := f.Stat(); err == nil && info.Mode()&os.ModeCharDevice != 0 {
				t.color = true
			}
		}
	}
	return t
}

func (t *updateTable) paint(s, code string) string {
	if !t.color || code == "" {
		return s
	}
	return "\x1b[" + code + "m" + s + "\x1b[0m"
}

func (t *updateTable) fit(width int) {
	if width < 62 {
		t.compact = true
		return
	}
	t.eventColumns = min(eventWidth, width-dateWidth-levelWidth-10)
}
func (t *updateTable) border() {
	if t.compact {
		return
	}
	_, _ = fmt.Fprintln(t.w, t.paint("+"+strings.Repeat("-", dateWidth+2)+"+"+strings.Repeat("-", levelWidth+2)+"+"+strings.Repeat("-", t.eventColumns+2)+"+", "34"))
}
func (t *updateTable) begin() {
	if t.started {
		return
	}
	t.started = true
	if t.compact {
		_, _ = fmt.Fprintln(t.w, "Update Toolbox V2")
		return
	}
	inner := dateWidth + levelWidth + t.eventColumns + 8
	title := "Update Toolbox V2"
	left := (inner - len(title)) / 2
	_, _ = fmt.Fprintln(t.w, t.paint("+"+strings.Repeat("-", inner)+"+", "34"))
	_, _ = fmt.Fprintf(t.w, "%s%s%s%s%s\n", t.paint("|", "34"), strings.Repeat(" ", left), title, strings.Repeat(" ", inner-left-len(title)), t.paint("|", "34"))
	t.border()
	t.row("Date & time (server TZ)", "Level", "Event", "")
	t.border()
}
func (t *updateTable) row(at, level, message, code string) {
	edge := t.paint("|", "34")
	_, _ = fmt.Fprintf(t.w, "%s %-*s %s %s %s %s %s\n", edge, dateWidth, at, edge, t.paint(fmt.Sprintf("%-*s", levelWidth, level), code), edge, t.paint(fmt.Sprintf("%-*s", t.eventColumns, message), code), edge)
}

func (t *updateTable) WriteLine(line string) {
	t.begin()
	at, level, id, message, ok := updatelog.SplitLine(line)
	if !ok {
		// Shared logging emits canonical lines. Do not dump malformed text.
		return
	}
	// The journal operation ID is already recorded as an event. Keep the
	// table compact; the complete ID remains on every persistent log line.
	if t.showID {
		message += " [" + id + "]"
	}
	code := ""
	switch level {
	case "ERROR":
		code = "31"
	case "WARN":
		code = "33"
	case "SUCCESS":
		code = "32"
	}
	if t.compact {
		_, _ = fmt.Fprintln(t.w, t.paint(at+" ["+level+"] "+message, code))
		return
	}
	for i, part := range wrapEvent(message, t.eventColumns) {
		if i > 0 {
			at = ""
			level = ""
		}
		t.row(at, level, part, code)
	}
}

func wrapEvent(s string, width int) []string {
	var out []string
	r := []rune(s)
	for len(r) > width {
		n := width
		for i := width - 1; i > 0; i-- {
			if r[i] == ' ' {
				n = i
				break
			}
		}
		out = append(out, string(r[:n]))
		r = r[n:]
		if len(r) > 0 && r[0] == ' ' {
			r = r[1:]
		}
	}
	return append(out, string(r))
}

func (t *updateTable) Close() {
	if t.started {
		t.border()
		t.started = false
	}
}
