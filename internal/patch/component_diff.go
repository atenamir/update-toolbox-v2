package patch

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os/exec"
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

	if err := checkGitRepository(plan.RepoPath); err != nil {
		return nil, fmt.Errorf(
			"component %q: %w",
			plan.Name, err,
		)
	}

	cmd := exec.Command(
		"git",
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
	cmd.Dir = plan.RepoPath

	output, err := cmd.Output()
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

		if err := requireSupportedDependencyChange(path); err != nil {
			return nil, err
		}

		change := ComponentFileChange{
			Path:   path,
			Status: status,
		}

		switch status {
		case "A", "M":
			hash, err := hashGitFileAtCommit(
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
	cmd := exec.Command(
		"git",
		"show",
		commit+":"+path,
	)
	cmd.Dir = repoPath

	hasher := sha256.New()
	var stderr bytes.Buffer

	cmd.Stdout = hasher
	cmd.Stderr = &stderr

	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf(
			"git show: %s: %w",
			strings.TrimSpace(stderr.String()),
			err,
		)
	}

	return hex.EncodeToString(hasher.Sum(nil)), nil
}
