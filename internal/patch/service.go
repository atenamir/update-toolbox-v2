package patch

import (
	"fmt"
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

	// 3. Find changed files.
	changedFiles, err := GetChangedFiles(
		repoPath,
		from.Version,
		to.Version,
	)
	if err != nil {
		return PatchManifest{}, fmt.Errorf(
			"get changed files: %w", err,
		)
	}

	// Never read protected customer configuration into a generated patch.
	filtered := changedFiles[:0]
	for _, file := range changedFiles {
		if !configuredProtectedPath(file.Path, extra) {
			filtered = append(filtered, file)
		}
	}
	changedFiles = filtered

	// 4. Build the manifest with SHA-256 hashes.
	patchManifest, err := BuildPatchManifestWithHashes(
		repoPath,
		from.Version,
		to.Version,
		changedFiles,
	)
	if err != nil {
		return PatchManifest{}, fmt.Errorf(
			"build patch manifest: %w", err,
		)
	}

	if target != nil {
		selected := *target
		patchManifest.Target = &selected
	}

	// 5. Create and verify the archive safely.
	if err := CreatePatchArchiveSafe(
		patchManifest,
		repoPath,
		outputPath,
	); err != nil {
		return PatchManifest{}, fmt.Errorf(
			"create patch archive: %w", err,
		)
	}

	return patchManifest, nil
}
