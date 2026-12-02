package workflow

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/atenamir/update-toolbox-v2/internal/runtimeconfig"
)

func testConfig() runtimeconfig.Config {
	c := runtimeconfig.Default()
	c.Commands = map[string]runtimeconfig.Command{
		"first":  {Executable: "/usr/bin/true", Args: []string{"alpha"}, TimeoutSeconds: 3},
		"second": {Executable: "/usr/bin/false", TimeoutSeconds: 2},
	}
	c.Workflows = map[string][]string{"baadbaan": {"first", "second"}}
	if runtime.GOOS == "windows" {
		c.Target = runtimeconfig.Target{OS: "linux", Arch: "amd64"}
		c.BackupDir = "/tmp"
	}
	return c
}

func TestWorkflowBuildPlanFromJSONCommands(t *testing.T) {
	c := testConfig()
	plan, err := BuildPlan(c, "baadbaan")
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Steps) != 2 || plan.Steps[0].Name != "first" || plan.Steps[0].TimeoutSeconds != 3 {
		t.Fatalf("unexpected workflow: %+v", plan)
	}
	if len(plan.Steps[0].Args) != 1 || plan.Steps[0].Args[0] != "alpha" {
		t.Fatal("command arguments lost")
	}
}

func TestWorkflowRejectsMissingComponentOrUnsafeCommand(t *testing.T) {
	c := testConfig()
	if _, err := BuildPlan(c, "discovery"); err == nil {
		t.Fatal("missing workflow allowed")
	}
	c.Workflows["baadbaan"] = []string{"not-defined"}
	if _, err := BuildPlan(c, "baadbaan"); err == nil {
		t.Fatal("undefined command accepted")
	}
	c = testConfig()
	command := c.Commands["first"]
	command.Executable = "sh"
	c.Commands["first"] = command
	if _, err := BuildPlan(c, "baadbaan"); err == nil {
		t.Fatal("relative executable accepted")
	}
}

func TestWorkflowRunnerDoesNotInvokeShell(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Linux isolated subprocess fixture")
	}
	dir := t.TempDir()
	target := filepath.Join(dir, "called")
	script := filepath.Join(dir, "run.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nprintf '%s' \"$1\" > \"$2\"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	arg := "hello; touch /tmp/toolbox-must-not-run"
	plan := Plan{Component: "baadbaan", Steps: []Step{
		{Name: "write", Executable: script, Args: []string{arg, target}, TimeoutSeconds: 5},
	}}
	if err := Run(context.Background(), plan, nil); err != nil {
		t.Fatal(err)
	}
	contents, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(string(contents)) != arg {
		t.Fatalf("command arguments were shell-interpolated: %q", contents)
	}
}

func TestWorkflowRunRejectsEmptyPlan(t *testing.T) {
	if err := Run(context.Background(), Plan{}, nil); err == nil {
		t.Fatal("empty plan allowed")
	}
}
