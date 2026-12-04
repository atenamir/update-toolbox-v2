package patch

import (
	"context"
	"fmt"
	"os"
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
	return buildComponentRepositoryPlanContext(context.Background(), releases, repositoryPaths)
}

func buildComponentRepositoryPlanContext(ctx context.Context, releases []Manifest, repositoryPaths map[string]string) ([]ComponentRepositoryPlan, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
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

		if err := checkGitRepositoryContext(ctx, absolutePath); err != nil {
			return nil, fmt.Errorf(
				"invalid repository for %q: %w",
				change.Name, err,
			)
		}

		fromCommit, err := resolveTagContext(ctx,
			absolutePath,
			change.FromVersion,
		)
		if err != nil {
			return nil, fmt.Errorf(
				"resolve from tag for %q: %w",
				change.Name, err,
			)
		}

		toCommit, err := resolveTagContext(ctx,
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
		if output, err := gitOutput(ctx, absolutePath, "merge-base", "--is-ancestor", fromCommit, toCommit); err != nil {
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
	return checkGitRepositoryContext(context.Background(), repoPath)
}

func checkGitRepositoryContext(ctx context.Context, repoPath string) error {
	output, err := gitOutput(ctx, repoPath, "rev-parse", "--is-inside-work-tree")
	if err != nil {
		return err
	}
	if strings.TrimSpace(string(output)) != "true" {
		return fmt.Errorf("path is not a Git working tree")
	}
	return nil
}

func resolveComponentTag(repoPath, tag string) (string, error) {
	return resolveTagContext(context.Background(), repoPath, tag)
}
