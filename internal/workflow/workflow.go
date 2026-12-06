package workflow

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/atenamir/update-toolbox-v2/internal/runtimeconfig"
)

// ErrExternalExecutionUncertain means a canceled local command may still have
// a remote or container-side writer. Never infer remote termination from it.
var ErrExternalExecutionUncertain = errors.New("external execution termination unverified")

type Step struct {
	Name           string   `json:"name"`
	Executable     string   `json:"executable"`
	Args           []string `json:"args"`
	TimeoutSeconds int      `json:"timeout_seconds"`
}
type Plan struct {
	Component string `json:"component"`
	Steps     []Step `json:"steps"`
}

// BuildPlan resolves an allowlisted component's ordered commands from an
// operator-supplied JSON file. No shell interpolation and no commands run.
func BuildPlan(config runtimeconfig.Config, component string) (Plan, error) {
	if err := config.Validate(); err != nil {
		return Plan{}, err
	}
	names, ok := config.Workflows[component]
	if !ok {
		return Plan{}, fmt.Errorf("no configured workflow for %q", component)
	}
	plan := Plan{Component: component, Steps: make([]Step, 0, len(names))}
	for _, name := range names {
		command := config.Commands[name]
		if strings.TrimSpace(command.Executable) == "" {
			return Plan{}, fmt.Errorf("missing executable for %q", name)
		}
		absolute := filepath.IsAbs(command.Executable)
		if config.Target.OS != "windows" {
			absolute = path.IsAbs(command.Executable) && !strings.Contains(command.Executable, "\\")
		}
		if !absolute {
			return Plan{}, fmt.Errorf("command %q must use an absolute executable path", name)
		}
		for _, arg := range command.Args {
			if strings.ContainsRune(arg, 0) {
				return Plan{}, fmt.Errorf("invalid argument for %q", name)
			}
		}
		timeout := command.TimeoutSeconds
		if timeout == 0 {
			timeout = 120
		}
		plan.Steps = append(plan.Steps, Step{
			Name: name, Executable: command.Executable,
			Args: append([]string(nil), command.Args...), TimeoutSeconds: timeout,
		})
	}
	return plan, nil
}

// ConfigureLocalProcess applies the same bounded cancellation behavior to
// internal host tool invocations. It does not prove remote process exit.
func ConfigureLocalProcess(cmd *exec.Cmd) { configureProcess(cmd) }

// Run executes a reviewed workflow from trusted configuration. Callers must
// have already authenticated their bundle, verified versions (no downgrade),
// created a complete backup, and acquired a durable lock. Do not expose this
// function to arbitrary HTTP requests or untrusted configuration.
func Run(ctx context.Context, plan Plan, onStep func(index int, phase string) error) error {
	if ctx == nil {
		return errors.New("context required")
	}
	if len(plan.Steps) == 0 {
		return errors.New("empty execution plan")
	}
	for index, step := range plan.Steps {
		if err := ctx.Err(); err != nil {
			return err
		}
		if onStep != nil {
			if err := onStep(index, "starting"); err != nil {
				return err
			}
		}
		stepCtx, cancel := context.WithTimeout(ctx, time.Duration(step.TimeoutSeconds)*time.Second)
		command := exec.CommandContext(stepCtx, step.Executable, step.Args...)
		configureProcess(command)
		command.WaitDelay = 2 * time.Second
		// Avoid accidentally executing with inherited shell code; all args
		// are explicit and sourced from a trusted local configuration.
		var stdout, stderr limitedOutput
		command.Stderr = &stderr
		command.Stdout = &stdout
		started := time.Now()
		err := command.Run()
		contextErr := stepCtx.Err()
		cancel()
		reportCommand(ctx, step.Name, command.ProcessState, err, contextErr, stdout, stderr, time.Since(started))
		if err != nil || contextErr != nil {
			if errors.Is(contextErr, context.DeadlineExceeded) {
				return fmt.Errorf("command %q timed out: %w", step.Name, errors.Join(err, contextErr, ErrExternalExecutionUncertain))
			}
			if contextErr != nil || errors.Is(err, exec.ErrWaitDelay) {
				return fmt.Errorf("command %q canceled or termination uncertain: %w", step.Name, errors.Join(err, contextErr, ErrExternalExecutionUncertain))
			}
			return fmt.Errorf("command %q failed: %w", step.Name, err)
		}
		if onStep != nil {
			if err := onStep(index, "succeeded"); err != nil {
				return err
			}
		}
	}
	return nil
}

type limitedOutput struct {
	data  []byte
	total int64
}

func (l *limitedOutput) Write(p []byte) (int, error) {
	l.total += int64(len(p))
	const limit = 1024
	room := limit - len(l.data)
	if room > len(p) {
		room = len(p)
	}
	if room > 0 {
		l.data = append(l.data, p[:room]...)
	}
	return len(p), nil
}
func (l *limitedOutput) String() string { return string(l.data) }
