package patch

import (
	"archive/tar"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"os"
	"path"
	"strings"
)

// writeTarEntry writes one regular file into a TAR archive.
func writeTarEntry(
	tw *tar.Writer,
	name string,
	data []byte,
) error {
	return writeTarEntryMode(tw, name, data, 0644)
}

func writeTarEntryMode(tw *tar.Writer, name string, data []byte, mode int64) error {
	header := &tar.Header{
		Name:     name,
		Mode:     mode,
		Size:     int64(len(data)),
		Typeflag: tar.TypeReg,
	}

	if err := tw.WriteHeader(header); err != nil {
		return fmt.Errorf("write tar header %q: %w", name, err)
	}

	if _, err := tw.Write(data); err != nil {
		return fmt.Errorf("write tar content %q: %w", name, err)
	}

	return nil
}

// validPatchPath checks archive-relative file paths.
func validPatchPath(name string) bool {
	return name != "" &&
		name != "." &&
		!strings.HasPrefix(name, "/") &&
		!strings.Contains(name, "\\") &&
		!strings.Contains(name, ":") &&
		!strings.ContainsRune(name, '\x00') &&
		path.Clean(name) == name &&
		portablePatchPath(name) &&
		name != ".." &&
		!strings.HasPrefix(name, "../")
}

// ValidatePatchManifest checks archive metadata before writing.
func ValidatePatchManifest(manifest PatchManifest) error {
	if manifest.FormatVersion != 0 && manifest.FormatVersion != 2 {
		return fmt.Errorf("unsupported patch manifest format %d", manifest.FormatVersion)
	}
	if manifest.Target != nil {
		if err := manifest.Target.Validate(); err != nil {
			return fmt.Errorf("invalid patch target: %w", err)
		}
	}
	if strings.TrimSpace(manifest.FromVersion) == "" ||
		strings.TrimSpace(manifest.ToVersion) == "" {
		return fmt.Errorf("source and target versions are required")
	}

	if manifest.FromVersion == manifest.ToVersion {
		return fmt.Errorf("source and target versions must differ")
	}

	changedFiles := make([]ChangedFile, 0, len(manifest.Files))

	for _, file := range manifest.Files {
		changedFiles = append(changedFiles, ChangedFile{
			Path:   file.Path,
			Status: file.Status,
		})

		if strings.EqualFold(file.Path, "version.txt") {
			return fmt.Errorf(
				"version.txt is managed by the updater",
			)
		}

		if err := validateSourceIdentity(manifest.FormatVersion, file); err != nil {
			return err
		}
		switch file.Status {
		case "A", "M":
			if manifest.FormatVersion == 2 && file.Mode == 0 {
				return fmt.Errorf("missing target mode for %q", file.Path)
			}
			if file.Mode != 0 && file.Mode != 0644 && file.Mode != 0755 {
				return fmt.Errorf("unsupported target mode for %q", file.Path)
			}
			if len(file.SHA256) != 64 {
				return fmt.Errorf(
					"missing or invalid SHA256 for %q",
					file.Path,
				)
			}

			for _, c := range file.SHA256 {
				if !(c >= '0' && c <= '9') &&
					!(c >= 'a' && c <= 'f') {
					return fmt.Errorf(
						"invalid SHA256 for %q",
						file.Path,
					)
				}
			}

		case "D":
			if file.Mode != 0 {
				return fmt.Errorf("deleted file %q must not have a target mode", file.Path)
			}
			if file.SHA256 != "" {
				return fmt.Errorf(
					"deleted file %q must not have SHA256",
					file.Path,
				)
			}
		}
	}

	return ValidateChangedFiles(changedFiles)
}

// CreatePatchArchive writes a component patch archive.
// Normal callers should use CreatePatchArchiveSafe.
func CreatePatchArchive(
	manifest PatchManifest,
	repoPath string,
	outputPath string,
) (err error) {

	if err := ValidatePatchManifest(manifest); err != nil {
		return fmt.Errorf("validate patch manifest: %w", err)
	}

	// Read and verify all files before opening the output.
	type archiveFile struct {
		name string
		data []byte
		mode int64
	}

	files := make([]archiveFile, 0, len(manifest.Files))

	for _, changed := range manifest.Files {
		if changed.Status == "D" {
			continue
		}

		data, readErr := GetFileAtTag(
			repoPath,
			manifest.ToVersion,
			changed.Path,
		)
		if readErr != nil {
			return fmt.Errorf(
				"read target file %q: %w",
				changed.Path,
				readErr,
			)
		}

		actualHash := CalculateSHA256(data)
		if actualHash != changed.SHA256 {
			return fmt.Errorf(
				"SHA256 mismatch for %q",
				changed.Path,
			)
		}

		files = append(files, archiveFile{
			name: "files/" + changed.Path,
			data: data,
			mode: int64(targetPatchMode(changed)),
		})
	}

	manifestData, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return fmt.Errorf("encode patch manifest: %w", err)
	}

	file, err := os.Create(outputPath)
	if err != nil {
		return fmt.Errorf("create patch archive: %w", err)
	}

	defer func() {
		if closeErr := file.Close(); err == nil && closeErr != nil {
			err = closeErr
		}
	}()

	gzipWriter := gzip.NewWriter(file)
	tarWriter := tar.NewWriter(gzipWriter)

	defer func() {
		if closeErr := gzipWriter.Close(); err == nil && closeErr != nil {
			err = closeErr
		}
	}()

	defer func() {
		if closeErr := tarWriter.Close(); err == nil && closeErr != nil {
			err = closeErr
		}
	}()

	if err := writeTarEntry(
		tarWriter,
		"manifest.json",
		manifestData,
	); err != nil {
		return err
	}

	for _, entry := range files {
		if err := writeTarEntryMode(
			tarWriter,
			entry.name,
			entry.data,
			entry.mode,
		); err != nil {
			return err
		}
	}

	return nil
}

// Older lab manifests omitted mode and used ordinary non-executable files.
func targetPatchMode(file PatchFile) uint32 {
	if file.Mode == 0 {
		return 0644
	}
	return file.Mode
}

func validateSourceIdentity(format int, file PatchFile) error {
	if format == 0 || file.Status == "A" {
		if file.SourceSHA256 != "" || file.SourceMode != 0 {
			return fmt.Errorf("unexpected source identity for %q", file.Path)
		}
		return nil
	}
	if len(file.SourceSHA256) != 64 || strings.IndexFunc(file.SourceSHA256, func(c rune) bool {
		return !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f')
	}) >= 0 {
		return fmt.Errorf("missing or invalid source SHA256 for %q", file.Path)
	}
	if file.SourceMode != 0644 && file.SourceMode != 0755 {
		return fmt.Errorf("invalid source mode for %q", file.Path)
	}
	return nil
}
