package patch

import (
	"fmt"
	"os/exec"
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
	if err := cfg.Validate(); err != nil {
		return PatchManifest{}, err
	}
	return createPatchForTarget(manifestPath, repoPath, outputPath, &cfg.Target, cfg.AllProtectedPaths())
}

func createPatchForTarget(manifestPath, repoPath, outputPath string, target *runtimeconfig.Target, extra []string) (PatchManifest, error) {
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
	fromCommit, err := ResolveTag(repoPath, from.Version)
	if err != nil {
		return PatchManifest{}, err
	}
	toCommit, err := ResolveTag(repoPath, to.Version)
	if err != nil {
		return PatchManifest{}, err
	}
	if fromCommit == toCommit {
		return PatchManifest{}, fmt.Errorf("source and target commits are identical")
	}
	ancestry := exec.Command("git", "merge-base", "--is-ancestor", fromCommit, toCommit)
	ancestry.Dir = repoPath
	if output, err := ancestry.CombinedOutput(); err != nil {
		return PatchManifest{}, fmt.Errorf("target is not a proven descendant of source: %s: %w", strings.TrimSpace(string(output)), err)
	}
	return buildComponentArchiveManifest(ComponentRepositoryPlan{
		Name: "standalone", RepoPath: repoPath,
		FromTag: from.Version, ToTag: to.Version,
		FromCommit: fromCommit, ToCommit: toCommit,
	}, outputPath, target, extra)
}
