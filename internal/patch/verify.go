package patch

import (
	"archive/tar"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"strings"
)

const (
	maxManifestSize int64 = 1 << 20
	maxArchiveSize  int64 = 32 << 30
	maxArchiveFiles       = 100000
)

// =============== VerifyPatchArchive verifies a patch without returning its manifest ==============
func VerifyPatchArchive(archivePath string) error {
	return VerifyPatchArchiveWithPolicy(archivePath, nil)
}

func VerifyPatchArchiveWithPolicy(archivePath string, extra []string) error {
	manifest, err := ReadVerifiedPatchManifest(archivePath)
	if err != nil {
		return err
	}
	return ValidateProtectedManifest(manifest, extra)
}

// =============== ReadVerifiedPatchManifest checks the archive and returns ====================
// ================= the manifest only after successful verification ======================
func ReadVerifiedPatchManifest(
	archivePath string,
) (PatchManifest, error) {

	return ReadVerifiedPatchManifestContext(context.Background(), archivePath)
}

func ReadVerifiedPatchManifestContext(ctx context.Context, archivePath string) (PatchManifest, error) {
	stream, err := openBoundedArchiveContext(ctx, archivePath, maxArchiveSize+maxTarOverheadBytes)
	if err != nil {
		return PatchManifest{}, err
	}
	defer stream.Close()
	tr := stream.tar

	var manifest PatchManifest
	manifestFound := false

	archiveHashes := make(map[string]string)
	archiveModes := make(map[string]int64)
	var totalSize int64
	entryCount := 0

	for {
		header, err := tr.Next()

		if err == io.EOF {
			break
		}

		if err != nil {
			return PatchManifest{}, fmt.Errorf(
				"read archive: %w", err,
			)
		}

		entryCount++
		if entryCount > maxArchiveFiles {
			return PatchManifest{}, fmt.Errorf(
				"too many archive entries",
			)
		}

		if header.Typeflag != tar.TypeReg &&
			header.Typeflag != tar.TypeRegA {
			return PatchManifest{}, fmt.Errorf(
				"unsupported archive entry: %q",
				header.Name,
			)
		}

		if header.Size < 0 ||
			header.Size > maxComponentFileSize ||
			header.Size > maxArchiveSize-totalSize {
			return PatchManifest{}, fmt.Errorf(
				"archive size limit exceeded",
			)
		}

		totalSize += header.Size

		if header.Name == "manifest.json" {
			if manifestFound {
				return PatchManifest{}, fmt.Errorf(
					"duplicate manifest.json",
				)
			}

			manifestFound = true

			if header.Size > maxManifestSize {
				return PatchManifest{}, fmt.Errorf(
					"manifest is too large",
				)
			}

			data, err := io.ReadAll(
				io.LimitReader(tr, maxManifestSize+1),
			)
			if err != nil {
				return PatchManifest{}, fmt.Errorf(
					"read manifest: %w", err,
				)
			}

			if int64(len(data)) != header.Size {
				return PatchManifest{}, fmt.Errorf(
					"incomplete manifest",
				)
			}

			if err := json.Unmarshal(data, &manifest); err != nil {
				return PatchManifest{}, fmt.Errorf(
					"decode manifest: %w", err,
				)
			}

			continue
		}

		if !strings.HasPrefix(header.Name, "files/") {
			return PatchManifest{}, fmt.Errorf(
				"unexpected archive entry: %q",
				header.Name,
			)
		}

		relativePath := strings.TrimPrefix(
			header.Name,
			"files/",
		)

		if !validPatchPath(relativePath) {
			return PatchManifest{}, fmt.Errorf(
				"unsafe archive path %q",
				header.Name,
			)
		}

		if _, exists := archiveHashes[relativePath]; exists {
			return PatchManifest{}, fmt.Errorf(
				"duplicate archive file %q",
				relativePath,
			)
		}

		hasher := sha256.New()

		if _, err := io.CopyN(
			hasher,
			tr,
			header.Size,
		); err != nil {
			return PatchManifest{}, fmt.Errorf(
				"read archive file %q: %w",
				relativePath,
				err,
			)
		}

		archiveModes[relativePath] = header.Mode
		archiveHashes[relativePath] = hex.EncodeToString(
			hasher.Sum(nil),
		)
	}

	//================ Consume remaining gzip data to check its trailer and CRC ======================
	if err := stream.finish(); err != nil {
		return PatchManifest{}, fmt.Errorf(
			"invalid gzip data: %w",
			err,
		)
	}

	if !manifestFound {
		return PatchManifest{}, fmt.Errorf(
			"manifest.json not found",
		)
	}

	//================ Reuse the same validation rules as archive creation ================
	if err := ValidatePatchManifest(manifest); err != nil {
		return PatchManifest{}, fmt.Errorf(
			"invalid patch manifest: %w",
			err,
		)
	}

	seenPaths := make(map[string]bool, len(manifest.Files))

	for _, changed := range manifest.Files {
		if err := ctx.Err(); err != nil {
			return PatchManifest{}, err
		}
		seenPaths[changed.Path] = true

		switch changed.Status {
		case "A", "M":
			if archiveModes[changed.Path] != int64(targetPatchMode(changed)) {
				return PatchManifest{}, fmt.Errorf("file mode mismatch for %q", changed.Path)
			}
			actualHash, exists := archiveHashes[changed.Path]
			if !exists {
				return PatchManifest{}, fmt.Errorf(
					"missing archive file %q",
					changed.Path,
				)
			}

			expected, err := hex.DecodeString(changed.SHA256)
			if err != nil {
				return PatchManifest{}, fmt.Errorf(
					"invalid expected hash for %q: %w",
					changed.Path,
					err,
				)
			}

			actual, err := hex.DecodeString(actualHash)
			if err != nil {
				return PatchManifest{}, fmt.Errorf(
					"invalid calculated hash for %q: %w",
					changed.Path,
					err,
				)
			}

			if !equalSHA256(expected, actual) {
				return PatchManifest{}, fmt.Errorf(
					"SHA256 mismatch for %q",
					changed.Path,
				)
			}

		case "D":
			if _, exists := archiveHashes[changed.Path]; exists {
				return PatchManifest{}, fmt.Errorf(
					"deleted file is archived: %q",
					changed.Path,
				)
			}
		}
	}

	for filePath := range archiveHashes {
		if !seenPaths[filePath] {
			return PatchManifest{}, fmt.Errorf(
				"unexpected archive file %q",
				filePath,
			)
		}
	}

	return manifest, nil
}

func equalSHA256(a, b []byte) bool {
	if len(a) != sha256.Size || len(b) != sha256.Size {
		return false
	}

	return subtle.ConstantTimeCompare(a, b) == 1
}
