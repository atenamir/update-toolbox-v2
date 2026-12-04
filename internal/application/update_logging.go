package application

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/atenamir/update-toolbox-v2/internal/engine"
	"github.com/atenamir/update-toolbox-v2/internal/orchestrator"
	"github.com/atenamir/update-toolbox-v2/internal/runtimeconfig"
	"github.com/atenamir/update-toolbox-v2/internal/updatelog"
	"github.com/atenamir/update-toolbox-v2/internal/version"
	"github.com/atenamir/update-toolbox-v2/internal/workflow"
)

type updateLog struct {
	file    *updatelog.File
	display func(string)
	id      string
	percent int
	warned  bool
}

func openUpdateLog(cfg runtimeconfig.Config, display func(string)) (*updateLog, error) {
	name := cfg.LogFile
	if name == "" {
		name = updatelog.LegacyPath
		if _, err := os.Stat(filepath.Dir(name)); errors.Is(err, os.ErrNotExist) {
			// Isolated lab hosts do not contain the installed V1 directory.
			name = filepath.Join(cfg.StateDir, "updatetoolbox.log")
		}
	}
	size, count := cfg.LogMaxSizeMB, cfg.LogMaxBackups
	if size == 0 {
		size = 100
	}
	if count == 0 {
		count = 5
	}
	f, err := updatelog.Open(name, int64(size)<<20, count)
	if err != nil {
		return nil, fmt.Errorf("cannot open update log: %w", err)
	}
	id, err := orchestrator.NewOperationID()
	if err != nil {
		return nil, err
	}
	return &updateLog{file: f, display: display, id: "attempt-" + id}, nil
}

func (l *updateLog) event(level, message string) {
	if l == nil {
		return
	}
	line := updatelog.Line(time.Now(), level, l.id, message)
	if err := l.append(line); err != nil && !l.warned {
		// A logging failure must never rewrite the result of a completed
		// update or prevent compensation. The durable journal is authoritative.
		l.warned = true
		// Do not repeatedly wait for a broken/locked sink during recovery.
		l.file = nil
		_, _ = fmt.Fprintln(os.Stderr, updatelog.Line(time.Now(), "WARN", l.id, "Update log write failed; consult operation journal"))
		_, _ = fmt.Fprintln(os.Stderr, line)
	}
	if l.display != nil {
		l.display(line)
	}
}

func (l *updateLog) append(line string) error {
	if l.file == nil {
		_, err := fmt.Fprintln(os.Stderr, line)
		return err
	}
	return l.file.Append(line)
}

// An unwritable log at admission prevents starting a new update. Later
// logging errors must not block recovery or change a committed result.
func (l *updateLog) begin() error {
	line := updatelog.Line(time.Now(), "INFO", l.id, "================ Update Toolbox V2 ================")
	if err := l.append(line); err != nil {
		return fmt.Errorf("cannot write initial update log: %w", err)
	}
	if l.display != nil {
		l.display(line)
	}
	return nil
}

func (l *updateLog) progress(result engine.Result) {
	if l == nil {
		return
	}
	if l.id != result.OperationID {
		l.event("INFO", "Operation ID: "+result.OperationID)
		l.id = result.OperationID
	}
	p := result.State.Progress()
	oldPercent := l.percent
	l.percent = p.Percent
	for _, item := range result.State.Steps {
		if item.Status == orchestrator.StatusRunning {
			l.event("INFO", stageLabel(item.Step.Command)+" ...")
			break
		}
		if item.Status == orchestrator.StatusFailed {
			l.event("ERROR", stageLabel(item.Step.Command)+" failed")
			break
		}
	}
	if p.Percent != oldPercent {
		l.event("INFO", fmt.Sprintf("%s (%d/%d steps)", updatelog.Bar(p.Percent), p.CompletedSteps, p.TotalSteps))
	}
}

func stageLabel(name string) string {
	component, suffix, ok := strings.Cut(name, ".")
	if !ok {
		suffix = name
		component = ""
	}
	labels := map[string]string{
		"locked-preflight":        "Validate installed version and acquire update lock",
		"maintenance-enter":       "Enter maintenance mode",
		"snapshot-backup":         "Get backup and verify integrity",
		"database-backup":         "Database backup",
		"git-backup":              "Back up Git state",
		"files-apply":             "Apply patch files",
		"database-migrate":        "Run database migration",
		"composer-autoload":       "Refresh Composer autoload",
		"rollback":                "Restore backup",
		"health-check":            "Check service health",
		"rollback-health-check":   "Check restored service health",
		"public-health-check":     "Check public service health",
		"internal-start":          "Start service",
		"maintenance-exit":        "Release maintenance mode",
		"verified-before-release": "Verify before releasing traffic",
		"writer-fence-check":      "Verify database writers are stopped",
	}
	label, ok := labels[suffix]
	if !ok {
		label = strings.ReplaceAll(suffix, "-", " ")
	}
	if component != "" {
		return component + " — " + label
	}
	return label
}

func safeUpdateReason(err error, phase string) string {
	switch {
	case errors.Is(err, version.ErrSameVersion):
		return "You are already using this version."
	case errors.Is(err, version.ErrDowngrade):
		return "Downgrade is not allowed."
	case errors.Is(err, version.ErrInstalledMismatch):
		return "Patch source does not match installed version."
	case errors.Is(err, workflow.ErrExternalExecutionUncertain):
		return "External command termination not verified; manual recovery required."
	case errors.Is(err, context.DeadlineExceeded):
		return "Operation timed out."
	case errors.Is(err, context.Canceled):
		return "Operation cancelled."
	case errors.Is(err, os.ErrPermission):
		return "Permission denied."
	case errors.Is(err, os.ErrNotExist):
		return "Required file not found."
	default:
		return phase + " failed; inspect operation journal and protected service logs."
	}
}

// LogRejectedUpload records a rejected, authenticated update admission.
// No request filename, filesystem path or raw parser error is logged.
func LogRejectedUpload(cfg runtimeconfig.Config) {
	l, err := openUpdateLog(cfg, nil)
	if err != nil {
		_, _ = fmt.Fprintln(os.Stderr, updatelog.Line(time.Now(), "WARN", "", "Update log unavailable for rejected upload"))
		return
	}
	l.event("ERROR", "Patch upload rejected: file or signature unavailable in approved inventory")
	l.event("ERROR", "Update process failed before execution")
}

// measure adds visible sub-stage timing without changing the execution plan,
// persisted progress or error propagation.
func (l *updateLog) measure(label string, fn func() error) error {
	if l == nil {
		return fn()
	}
	started := time.Now()
	l.event("INFO", label+" ...")
	err := fn()
	elapsed := time.Since(started).Round(time.Millisecond)
	if err != nil {
		l.event("ERROR", fmt.Sprintf("%s — %s (%s)", label, safeUpdateReason(err, "Stage"), elapsed))
	} else {
		l.event("INFO", fmt.Sprintf("%s completed (%s)", label, elapsed))
	}
	return err
}
