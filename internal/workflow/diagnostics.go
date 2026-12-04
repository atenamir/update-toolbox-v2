package workflow

import (
	"context"
	"errors"
	"os"
	"strings"
	"time"
)

// CommandReport contains no command arguments or raw stdout/stderr.
// Diagnostics use a small allowlist of fixed phrases, not redaction guesses.
type CommandReport struct {
	Name                     string
	ExitCode                 int
	StdoutBytes, StderrBytes int64
	Diagnostic               string
	Duration                 time.Duration
}

type commandObserverKey struct{}

func WithCommandObserver(ctx context.Context, observer func(CommandReport)) context.Context {
	return context.WithValue(ctx, commandObserverKey{}, observer)
}

func reportCommand(ctx context.Context, name string, state *os.ProcessState, err, contextErr error, stdout, stderr limitedOutput, duration time.Duration) {
	observer, ok := ctx.Value(commandObserverKey{}).(func(CommandReport))
	if !ok || observer == nil {
		return
	}
	report := CommandReport{Name: name, ExitCode: -1, StdoutBytes: stdout.total, StderrBytes: stderr.total, Duration: duration, Diagnostic: "completed"}
	if state != nil {
		report.ExitCode = state.ExitCode()
	}
	if contextErr != nil || err != nil {
		sample := strings.ToLower(stdout.String() + " " + stderr.String())
		switch {
		case errors.Is(contextErr, context.DeadlineExceeded):
			report.Diagnostic = "timeout"
		case contextErr != nil:
			report.Diagnostic = "cancelled"
		case strings.Contains(sample, "no space left on device"):
			report.Diagnostic = "insufficient disk space"
		case strings.Contains(sample, "permission denied"):
			report.Diagnostic = "permission denied"
		case strings.Contains(sample, "access denied"):
			report.Diagnostic = "access denied"
		case strings.Contains(sample, "connection refused"):
			report.Diagnostic = "connection refused"
		case strings.Contains(sample, "no such file or directory"):
			report.Diagnostic = "required file missing"
		case state == nil:
			report.Diagnostic = "process could not start"
		default:
			report.Diagnostic = "external command failed; inspect protected service logs"
		}
	}
	observer(report)
}
