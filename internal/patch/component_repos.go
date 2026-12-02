package patch

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// =================== ComponentRepositoryPlan contains the repository and ================
// ==================== exact Git revisions required to update one component =====================
type ComponentRepositoryPlan struct {
	Name       string
	RepoPath   string
	FromTag    string
	ToTag      string
	FromCommit string
	ToCommit   string
}

// ================== BuildComponentRepositoryPlan connects changed components =================
// =============== to their repositories and resolves their Git tags =================
func BuildComponentRepositoryPlan(
	releases []Manifest,
	repositoryPaths map[string]string,
) ([]ComponentRepositoryPlan, error) {

	changes, err := GetChangedComponents(releases)
	if err != nil {
		return nil, fmt.Errorf("detect component changes: %w", err)
	}

	plans := make(
		[]ComponentRepositoryPlan,
		0,
		len(changes),
	)

	for _, change := range changes {
		repoPath := strings.TrimSpace(
			repositoryPaths[change.Name],
		)

		if repoPath == "" {
			return nil, fmt.Errorf(
				"repository path is missing for %q",
				change.Name,
			)
		}

		if strings.TrimSpace(change.FromVersion) == "" ||
			strings.TrimSpace(change.ToVersion) == "" {
			return nil, fmt.Errorf(
				"component %q has an empty version",
				change.Name,
			)
		}

		absolutePath, err := filepath.Abs(repoPath)
		if err != nil {
			return nil, fmt.Errorf(
				"resolve repository %q: %w",
				change.Name, err,
			)
		}

		info, err := os.Stat(absolutePath)
		if err != nil {
			return nil, fmt.Errorf(
				"inspect repository %q: %w",
				change.Name, err,
			)
		}

		if !info.IsDir() {
			return nil, fmt.Errorf(
				"repository path is not a directory: %q",
				absolutePath,
			)
		}

		if err := checkGitRepository(absolutePath); err != nil {
			return nil, fmt.Errorf(
				"invalid repository for %q: %w",
				change.Name, err,
			)
		}

		fromCommit, err := resolveComponentTag(
			absolutePath,
			change.FromVersion,
		)
		if err != nil {
			return nil, fmt.Errorf(
				"resolve from tag for %q: %w",
				change.Name, err,
			)
		}

		toCommit, err := resolveComponentTag(
			absolutePath,
			change.ToVersion,
		)
		if err != nil {
			return nil, fmt.Errorf(
				"resolve to tag for %q: %w",
				change.Name, err,
			)
		}

		// Prove the target commit descends from the source commit.
		// Tag names alone cannot prove upgrade ordering (e.g. release-a/release-b).
		if fromCommit == toCommit {
			return nil, fmt.Errorf("component %q tags resolve to same commit", change.Name)
		}
		ancestry := exec.Command("git", "merge-base", "--is-ancestor", fromCommit, toCommit)
		ancestry.Dir = absolutePath
		if output, err := ancestry.CombinedOutput(); err != nil {
			return nil, fmt.Errorf("component %q target is not a proven descendant of source: %s: %w", change.Name, strings.TrimSpace(string(output)), err)
		}

		plans = append(plans, ComponentRepositoryPlan{
			Name:       change.Name,
			RepoPath:   absolutePath,
			FromTag:    change.FromVersion,
			ToTag:      change.ToVersion,
			FromCommit: fromCommit,
			ToCommit:   toCommit,
		})
	}

	return plans, nil
}

func checkGitRepository(repoPath string) error {
	cmd := exec.Command(
		"git",
		"-C",
		repoPath,
		"rev-parse",
		"--is-inside-work-tree",
	)

	output, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf(
			"git repository check failed: %s: %w",
			strings.TrimSpace(string(output)),
			err,
		)
	}

	if strings.TrimSpace(string(output)) != "true" {
		return fmt.Errorf("path is not a Git working tree")
	}

	return nil
}

func resolveComponentTag(
	repoPath, tag string,
) (string, error) {
	if strings.TrimSpace(tag) == "" {
		return "", fmt.Errorf("tag cannot be empty")
	}

	//================= Accept actual tags only, not arbitrary Git expressions =======================
	cmd := exec.Command(
		"git",
		"-C",
		repoPath,
		"rev-parse",
		"--verify",
		"--end-of-options",
		"refs/tags/"+tag+"^{commit}",
	)

	output, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf(
			"tag %q not found or not a commit: %s: %w",
			tag,
			strings.TrimSpace(string(output)),
			err,
		)
	}

	commit := strings.TrimSpace(string(output))
	if commit == "" {
		return "", fmt.Errorf("tag %q resolved to empty commit", tag)
	}

	return commit, nil
}
