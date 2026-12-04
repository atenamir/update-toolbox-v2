package patch

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/atenamir/update-toolbox-v2/internal/runtimeconfig"
)

type ChangedFile struct {
	Path   string
	Status string
}

// runGit executes Git without invoking a shell.
func executeGitCommand(repoPath string, args ...string) ([]byte, error) {
	return gitOutput(context.Background(), repoPath, args...)
}

func gitOutput(ctx context.Context, repoPath string, args ...string) ([]byte, error) {
	if ctx == nil || len(args) == 0 {
		return nil, fmt.Errorf("Git context and command required")
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	git, err := runtimeconfig.ExecutableFromEnv("TOOLBOX_GIT_BIN", "git")
	if err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, git, args...)
	cmd.Dir = repoPath
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "GIT_NO_LAZY_FETCH=1", "GIT_OPTIONAL_LOCKS=0")
	cmd.WaitDelay = 5 * time.Second
	stdout := boundedGitOutput{limit: 64 << 20}
	var stderr boundedGitStderr
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("git %s failed: %w: %s", args[0], err, strings.TrimSpace(stderr.String()))
	}
	return stdout.buffer.Bytes(), nil
}

// Do not embed bytes.Buffer: its ReadFrom method would bypass the bounded Write.
type boundedGitOutput struct {
	buffer bytes.Buffer
	limit  int
}

func (b *boundedGitOutput) Write(p []byte) (int, error) {
	if len(p) > b.limit-b.buffer.Len() {
		return 0, fmt.Errorf("Git output exceeds limit")
	}
	return b.buffer.Write(p)
}

// ResolveTag resolves a tag to an immutable commit hash.
func ResolveTag(repoPath, tag string) (string, error) {
	return resolveTagContext(context.Background(), repoPath, tag)
}

func resolveTagContext(ctx context.Context, repoPath, tag string) (string, error) {
	if tag == "" || strings.HasPrefix(tag, "-") {
		return "", fmt.Errorf("invalid git tag %q", tag)
	}

	output, err := gitOutput(ctx,
		repoPath,
		"rev-parse",
		"--verify",
		"--end-of-options",
		"refs/tags/"+tag+"^{commit}",
	)
	if err != nil {
		return "", fmt.Errorf("resolve tag %q: %w", tag, err)
	}

	commit := strings.TrimSpace(string(output))
	if !commitIDPattern.MatchString(commit) {
		return "", fmt.Errorf("tag did not resolve to a valid commit")
	}
	return commit, nil
}

// GetChangedFiles returns changes between two Git tags.
func GetChangedFiles(
	repoPath, fromTag, toTag string,
) ([]ChangedFile, error) {

	fromCommit, err := ResolveTag(repoPath, fromTag)
	if err != nil {
		return nil, err
	}

	toCommit, err := ResolveTag(repoPath, toTag)
	if err != nil {
		return nil, err
	}

	output, err := executeGitCommand(
		repoPath,
		"diff",
		"--name-status",
		"-z",
		"--no-renames",
		fromCommit,
		toCommit,
		"--",
	)
	if err != nil {
		return nil, fmt.Errorf("get changed files: %w", err)
	}

	if len(output) == 0 {
		return []ChangedFile{}, nil
	}

	if output[len(output)-1] != 0 {
		return nil, fmt.Errorf("invalid git diff output: missing NUL terminator")
	}

	fields := strings.Split(
		string(output[:len(output)-1]),
		"\x00",
	)

	if len(fields)%2 != 0 {
		return nil, fmt.Errorf("invalid git diff output")
	}

	changedFiles := make([]ChangedFile, 0, len(fields)/2)

	for i := 0; i < len(fields); i += 2 {
		status := fields[i]
		filePath := fields[i+1]

		if filePath == "" || !validPatchPath(filePath) {
			return nil, fmt.Errorf("unsafe git file path %q", filePath)
		}

		switch status {
		case "A", "M", "D":
			changedFiles = append(changedFiles, ChangedFile{
				Path:   filePath,
				Status: status,
			})

		default:
			return nil, fmt.Errorf(
				"unsupported git file status %q for %q",
				status,
				filePath,
			)
		}
	}

	return changedFiles, nil
}

// GetFileAtTag reads a file from a Git tag without checkout.
func GetFileAtTag(
	repoPath, tag, filePath string,
) ([]byte, error) {

	if !validPatchPath(filePath) {
		return nil, fmt.Errorf("unsafe file path %q", filePath)
	}

	commit, err := ResolveTag(repoPath, tag)
	if err != nil {
		return nil, err
	}

	data, err := executeGitCommand(
		repoPath,
		"show",
		commit+":"+filePath,
	)
	if err != nil {
		return nil, fmt.Errorf(
			"read file %q at tag %q: %w",
			filePath,
			tag,
			err,
		)
	}

	return data, nil
}
