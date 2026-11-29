package patch

import "fmt"

// CreatePatch coordinates the patch creation process.
func CreatePatch(
	manifestPath string,
	repoPath string,
	outputPath string,
) (PatchManifest, error) {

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
