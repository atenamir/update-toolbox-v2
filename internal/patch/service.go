package patch

import (
	"context"
	"fmt"
	"strings"

	"github.com/atenamir/update-toolbox-v2/internal/runtimeconfig"
)

// CreatePatch coordinates the patch creation process.
func CreatePatch(
	manifestPath string,
	repoPath string,
	outputPath string,
) (PatchManifest, error) {

	return CreatePatchForTarget(manifestPath, repoPath, outputPath, nil)
}

// CreatePatchForTarget binds a target OS and architecture into the archive manifest.
// A nil target keeps legacy lab-only patch generation compatible.
func CreatePatchForTarget(manifestPath, repoPath, outputPath string, target *runtimeconfig.Target) (PatchManifest, error) {
	return createPatchForTarget(manifestPath, repoPath, outputPath, target, nil)
}

func CreatePatchWithConfig(manifestPath, repoPath, outputPath string, cfg runtimeconfig.Config) (PatchManifest, error) {
	return CreatePatchWithConfigContext(context.Background(), manifestPath, repoPath, outputPath, cfg)
}

func CreatePatchWithConfigContext(ctx context.Context, manifestPath, repoPath, outputPath string, cfg runtimeconfig.Config) (PatchManifest, error) {
	if err := cfg.Validate(); err != nil {
		return PatchManifest{}, err
	}
	return createPatchForTargetContext(ctx, manifestPath, repoPath, outputPath, &cfg.Target, cfg.AllProtectedPaths())
}

func createPatchForTarget(manifestPath, repoPath, outputPath string, target *runtimeconfig.Target, extra []string) (PatchManifest, error) {
	return createPatchForTargetContext(context.Background(), manifestPath, repoPath, outputPath, target, extra)
}

func CreatePatchContext(ctx context.Context, manifestPath, repoPath, outputPath string) (PatchManifest, error) {
	return createPatchForTargetContext(ctx, manifestPath, repoPath, outputPath, nil, nil)
}

func createPatchForTargetContext(ctx context.Context, manifestPath, repoPath, outputPath string, target *runtimeconfig.Target, extra []string) (PatchManifest, error) {
	if ctx == nil {
		return PatchManifest{}, fmt.Errorf("context required")
	}
	if err := ctx.Err(); err != nil {
		return PatchManifest{}, err
	}
	if target != nil {
		if err := target.Validate(); err != nil {
			return PatchManifest{}, err
		}
	}
	// 1. Load and validate package releases.
	manifests, err := LoadManifest(manifestPath)
	if err != nil {
		return PatchManifest{}, fmt.Errorf(
			"load package manifest: %w", err,
		)
	}

	// 2. Select the last two releases, as in V1.
	from, to, err := SelectReleasePair(manifests)
	if err != nil {
		return PatchManifest{}, fmt.Errorf(
			"select releases: %w", err,
		)
	}

	// Resolve once, then use the same pinned commits for diff, source and
	// target hashes, and archive publication as the multi-component path.
	fromCommit, err := resolveTagContext(ctx, repoPath, from.Version)
	if err != nil {
		return PatchManifest{}, err
	}
	toCommit, err := resolveTagContext(ctx, repoPath, to.Version)
	if err != nil {
		return PatchManifest{}, err
	}
	if fromCommit == toCommit {
		return PatchManifest{}, fmt.Errorf("source and target commits are identical")
	}
	if output, err := gitOutput(ctx, repoPath, "merge-base", "--is-ancestor", fromCommit, toCommit); err != nil {
		return PatchManifest{}, fmt.Errorf("target is not a proven descendant of source: %s: %w", strings.TrimSpace(string(output)), err)
	}
	return buildComponentArchiveManifestContext(ctx, ComponentRepositoryPlan{
		Name: "standalone", RepoPath: repoPath,
		FromTag: from.Version, ToTag: to.Version,
		FromCommit: fromCommit, ToCommit: toCommit,
	}, outputPath, target, extra)
}
