package patch

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/atenamir/update-toolbox-v2/internal/runtimeconfig"
)

type PatchManifest struct {
	FormatVersion int                   `json:"format_version,omitempty"`
	FromVersion   string                `json:"from_version"`
	ToVersion     string                `json:"to_version"`
	Files         []PatchFile           `json:"files"`
	Target        *runtimeconfig.Target `json:"target,omitempty"`
	Composer      *ComposerTransition   `json:"composer,omitempty"`
}

type PatchFile struct {
	Path         string `json:"path"`
	Status       string `json:"status"`
	SHA256       string `json:"sha256,omitempty"`
	Mode         uint32 `json:"mode,omitempty"`
	SourceSHA256 string `json:"source_sha256,omitempty"`
	SourceMode   uint32 `json:"source_mode,omitempty"`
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
	return validateChangedFilesWithComposer(files, false)
}

func validateChangedFilesWithComposer(files []ChangedFile, composer bool) error {
	seen := make(map[string]bool, len(files))

	for _, file := range files {
		if !validPatchPath(file.Path) {
			return fmt.Errorf("unsafe patch path %q", file.Path)
		}

		// manifest.json is reserved for package metadata.
		if strings.EqualFold(file.Path, "manifest.json") {
			return fmt.Errorf("reserved patch path %q", file.Path)
		}

		if !composer || !vendorPathAllowed(file.Path) {
			if err := requireSupportedDependencyChange(file.Path); err != nil {
				return err
			}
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

	manifest.FormatVersion = 2
	fromCommit, err := ResolveTag(repoPath, fromVersion)
	if err != nil {
		return PatchManifest{}, err
	}
	toCommit, err := ResolveTag(repoPath, toVersion)
	if err != nil {
		return PatchManifest{}, err
	}
	for i := range manifest.Files {
		file := &manifest.Files[i]
		if file.Status == "M" || file.Status == "D" {
			if err := setSourceIdentity(file, repoPath, fromCommit); err != nil {
				return PatchManifest{}, err
			}
		}
		if file.Status == "A" || file.Status == "M" {
			blob, err := inspectComponentBlob(repoPath, toCommit, file.Path)
			if err != nil {
				return PatchManifest{}, err
			}
			if blob.size > maxComponentFileSize {
				return PatchManifest{}, fmt.Errorf("target blob exceeds size limit: %q", file.Path)
			}
			file.SHA256, err = writeGitBlob(io.Discard, repoPath, blob)
			if err != nil {
				return PatchManifest{}, err
			}
			file.Mode = uint32(blob.mode)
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

// setSourceIdentity uses a pinned Git blob, not the working tree or a
// movable tag. Git records executable status, not deployment ownership.
func setSourceIdentity(file *PatchFile, repoPath, commit string) error {
	return setSourceIdentityContext(context.Background(), file, repoPath, commit)
}

func setSourceIdentityContext(ctx context.Context, file *PatchFile, repoPath, commit string) error {
	blob, err := inspectComponentBlobContext(ctx, repoPath, commit, file.Path)
	if err != nil {
		return fmt.Errorf("inspect source %q: %w", file.Path, err)
	}
	if blob.size > maxComponentFileSize {
		return fmt.Errorf("source blob exceeds size limit: %q", file.Path)
	}
	digest, err := writeGitBlobContext(ctx, io.Discard, repoPath, blob)
	if err != nil {
		return fmt.Errorf("hash source %q: %w", file.Path, err)
	}
	file.SourceSHA256 = digest
	file.SourceMode = uint32(blob.mode)
	return nil
}
