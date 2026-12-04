package patch

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/atenamir/update-toolbox-v2/internal/runtimeconfig"
)

type PatchManifest struct {
	FromVersion string                `json:"from_version"`
	ToVersion   string                `json:"to_version"`
	Files       []PatchFile           `json:"files"`
	Target      *runtimeconfig.Target `json:"target,omitempty"`
}

type PatchFile struct {
	Path   string `json:"path"`
	Status string `json:"status"`
	SHA256 string `json:"sha256,omitempty"`
	Mode   uint32 `json:"mode,omitempty"`
}

// BuildPatchManifest creates a list of changed files.
// It does not read file contents or calculate hashes.
func BuildPatchManifest(
	fromVersion string,
	toVersion string,
	changedFiles []ChangedFile,
) PatchManifest {
	manifest := PatchManifest{
		FromVersion: fromVersion,
		ToVersion:   toVersion,
		Files:       make([]PatchFile, 0, len(changedFiles)),
	}

	for _, file := range changedFiles {
		manifest.Files = append(manifest.Files, PatchFile{
			Path:   file.Path,
			Status: file.Status,
		})
	}

	return manifest
}

// ValidateChangedFiles checks paths, statuses and duplicates.
func ValidateChangedFiles(files []ChangedFile) error {
	seen := make(map[string]bool, len(files))

	for _, file := range files {
		if !validPatchPath(file.Path) {
			return fmt.Errorf("unsafe patch path %q", file.Path)
		}

		// manifest.json is reserved for package metadata.
		if strings.EqualFold(file.Path, "manifest.json") {
			return fmt.Errorf("reserved patch path %q", file.Path)
		}

		if err := requireSupportedDependencyChange(file.Path); err != nil {
			return err
		}

		if protectedPatchPath(file.Path) {
			return fmt.Errorf("protected patch path %q", file.Path)
		}

		key := strings.ToLower(file.Path)
		if seen[key] {
			return fmt.Errorf("duplicate patch path %q", file.Path)
		}
		seen[key] = true

		switch file.Status {
		case "A", "M", "D":
			// Supported file operations.

		default:
			return fmt.Errorf(
				"unsupported status %q for %q",
				file.Status,
				file.Path,
			)
		}
	}

	return nil
}

// BuildPatchManifestWithHashes creates a validated
// manifest and calculates SHA-256 for A/M files.
func BuildPatchManifestWithHashes(
	repoPath string,
	fromVersion string,
	toVersion string,
	changedFiles []ChangedFile,
) (PatchManifest, error) {

	if strings.TrimSpace(fromVersion) == "" ||
		strings.TrimSpace(toVersion) == "" {
		return PatchManifest{}, fmt.Errorf(
			"source and target versions are required",
		)
	}

	if fromVersion == toVersion {
		return PatchManifest{}, fmt.Errorf(
			"source and target versions must be different",
		)
	}

	if err := ValidateChangedFiles(changedFiles); err != nil {
		return PatchManifest{}, err
	}

	manifest := BuildPatchManifest(
		fromVersion,
		toVersion,
		changedFiles,
	)

	for i := range manifest.Files {
		file := &manifest.Files[i]

		switch file.Status {
		case "A", "M":
			data, err := GetFileAtTag(
				repoPath,
				toVersion,
				file.Path,
			)
			if err != nil {
				return PatchManifest{}, fmt.Errorf(
					"read changed file %q: %w",
					file.Path,
					err,
				)
			}

			file.SHA256 = CalculateSHA256(data)
			commit, err := ResolveTag(repoPath, toVersion)
			if err != nil {
				return PatchManifest{}, err
			}
			blob, err := inspectComponentBlob(repoPath, commit, file.Path)
			if err != nil {
				return PatchManifest{}, err
			}
			file.Mode = uint32(blob.mode)

		case "D":
			// Deleted files have no content in target.
			file.SHA256 = ""
		}
	}

	return manifest, nil
}

// WritePatchManifest saves a manifest as formatted JSON.
func WritePatchManifest(
	manifest PatchManifest,
	outputPath string,
) error {

	data, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return fmt.Errorf(
			"encode patch manifest: %w",
			err,
		)
	}

	if err := os.WriteFile(outputPath, data, 0644); err != nil {
		return fmt.Errorf(
			"write patch manifest: %w",
			err,
		)
	}

	return nil
}
