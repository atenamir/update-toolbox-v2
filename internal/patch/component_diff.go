package patch

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"regexp"
	"strings"
)

// ComponentFileChange is a file change from two pinned commits.
type ComponentFileChange struct {
	Path   string
	Status string
	SHA256 string
}

var commitIDPattern = regexp.MustCompile(`^[a-fA-F0-9]{40}([a-fA-F0-9]{24})?$`)

// GetComponentChanges compares the exact commits stored
// in a ComponentRepositoryPlan, without resolving tags again.
func GetComponentChanges(
	plan ComponentRepositoryPlan,
) ([]ComponentFileChange, error) {
	return getComponentChanges(plan, nil)
}

func getComponentChanges(plan ComponentRepositoryPlan, extra []string) ([]ComponentFileChange, error) {
	return getComponentChangesContext(context.Background(), plan, extra)
}

func getComponentChangesContext(ctx context.Context, plan ComponentRepositoryPlan, extra []string) ([]ComponentFileChange, error) {
	return getComponentChangesWithComposer(ctx, plan, extra, false)
}

func getComponentChangesWithComposer(ctx context.Context, plan ComponentRepositoryPlan, extra []string, composer bool) ([]ComponentFileChange, error) {
	if strings.TrimSpace(plan.Name) == "" ||
		strings.TrimSpace(plan.RepoPath) == "" {
		return nil, fmt.Errorf("component name and repository are required")
	}

	if !commitIDPattern.MatchString(plan.FromCommit) ||
		!commitIDPattern.MatchString(plan.ToCommit) {
		return nil, fmt.Errorf(
			"component %q has invalid commit IDs",
			plan.Name,
		)
	}

	if err := checkGitRepositoryContext(ctx, plan.RepoPath); err != nil {
		return nil, fmt.Errorf(
			"component %q: %w",
			plan.Name, err,
		)
	}

	output, err := gitOutput(ctx, plan.RepoPath,
		"diff",
		"--no-ext-diff",
		"--no-textconv",
		"--name-status",
		"-z",
		"--no-renames",
		plan.FromCommit,
		plan.ToCommit,
		"--",
	)
	if err != nil {
		return nil, fmt.Errorf(
			"git diff for %q: %w",
			plan.Name, err,
		)
	}

	if len(output) == 0 {
		return []ComponentFileChange{}, nil
	}

	// With --name-status -z, Git writes:
	// status\0path\0status\0path\0...
	parts := bytes.Split(output, []byte{0})
	if len(parts) < 3 || len(parts[len(parts)-1]) != 0 ||
		(len(parts)-1)%2 != 0 {
		return nil, fmt.Errorf(
			"invalid Git diff output for %q",
			plan.Name,
		)
	}

	if (len(parts)-1)/2 > maxComponentFiles {
		return nil, fmt.Errorf("too many Git changes")
	}
	changes := make(
		[]ComponentFileChange,
		0,
		(len(parts)-1)/2,
	)

	seen := make(map[string]bool)

	for i := 0; i < len(parts)-1; i += 2 {
		status := string(parts[i])
		path := string(parts[i+1])

		if configuredProtectedPath(path, extra) {
			continue
		}

		if !validPatchPath(path) ||
			strings.EqualFold(path, "manifest.json") ||
			strings.EqualFold(path, "version.txt") {
			return nil, fmt.Errorf(
				"unsafe component path %q",
				path,
			)
		}

		if seen[path] {
			return nil, fmt.Errorf(
				"duplicate component path %q",
				path,
			)
		}
		seen[path] = true

		if !composer || (path != "composer.json" && path != "composer.lock") {
			if err := requireSupportedDependencyChange(path); err != nil {
				return nil, err
			}
		}

		change := ComponentFileChange{
			Path:   path,
			Status: status,
		}

		switch status {
		case "A", "M":
			hash, err := hashGitFileAtCommitContext(ctx,
				plan.RepoPath,
				plan.ToCommit,
				path,
			)
			if err != nil {
				return nil, fmt.Errorf(
					"hash component file %q: %w",
					path, err,
				)
			}
			change.SHA256 = hash

		case "D":
			// Deleted files have no target content or hash.

		default:
			return nil, fmt.Errorf(
				"unsupported Git change status %q for %q",
				status, path,
			)
		}

		changes = append(changes, change)
	}

	return changes, nil
}

// hashGitFileAtCommit reads Git object content, never
// an uncommitted working-tree file.
func hashGitFileAtCommit(
	repoPath, commit, path string,
) (string, error) {
	return hashGitFileAtCommitContext(context.Background(), repoPath, commit, path)
}

func hashGitFileAtCommitContext(ctx context.Context, repoPath, commit, path string) (string, error) {
	blob, err := inspectComponentBlobContext(ctx, repoPath, commit, path)
	if err != nil {
		return "", err
	}
	if blob.size > maxComponentFileSize {
		return "", fmt.Errorf("target Git blob exceeds file size limit: %q", path)
	}
	return writeGitBlobContext(ctx, io.Discard, repoPath, blob)
}
