package patch

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/atenamir/update-toolbox-v2/internal/runtimeconfig"
)

const (
	maxComponentFileSize  int64 = 8 << 30
	maxComponentTotalSize int64 = 32 << 30
	maxComponentFiles           = 100000
)

type componentBlob struct {
	objectID     string
	size         int64
	mode         int64
	preparedRoot string
	preparedPath string
}

// BuildComponentArchive builds and verifies a component
// patch archive using pinned Git commits.
func BuildComponentArchive(
	plan ComponentRepositoryPlan,
	outputPath string,
) error {
	return BuildComponentArchiveForTarget(plan, outputPath, nil)
}

// BuildComponentArchiveForTarget binds an explicit OS/architecture to a component.
func BuildComponentArchiveForTarget(plan ComponentRepositoryPlan, outputPath string, target *runtimeconfig.Target) error {
	return buildComponentArchive(plan, outputPath, target, nil)
}

func buildComponentArchive(plan ComponentRepositoryPlan, outputPath string, target *runtimeconfig.Target, extra []string) error {
	_, err := buildComponentArchiveManifest(plan, outputPath, target, extra)
	return err
}

func buildComponentArchiveManifest(plan ComponentRepositoryPlan, outputPath string, target *runtimeconfig.Target, extra []string) (PatchManifest, error) {
	return buildComponentArchiveManifestContext(context.Background(), plan, outputPath, target, extra)
}

func buildComponentArchiveManifestContext(ctx context.Context, plan ComponentRepositoryPlan, outputPath string, target *runtimeconfig.Target, extra []string) (PatchManifest, error) {
	return buildComponentArchiveWithComposer(ctx, plan, outputPath, target, extra, nil, "")
}

func buildComponentArchiveWithComposer(ctx context.Context, plan ComponentRepositoryPlan, outputPath string, target *runtimeconfig.Target, extra []string, input *VendorBuildInput, publicKey string) (PatchManifest, error) {
	if err := ctx.Err(); err != nil {
		return PatchManifest{}, err
	}
	if target != nil {
		if err := target.Validate(); err != nil {
			return PatchManifest{}, err
		}
	}
	if strings.TrimSpace(outputPath) == "" {
		return PatchManifest{}, fmt.Errorf("output path is required")
	}

	if plan.FromCommit == plan.ToCommit {
		return PatchManifest{}, fmt.Errorf("source and target commits are identical")
	}

	if strings.TrimSpace(plan.FromTag) == "" ||
		strings.TrimSpace(plan.ToTag) == "" {
		return PatchManifest{}, fmt.Errorf("component versions are required")
	}

	changes, err := getComponentChangesWithComposer(ctx, plan, extra, input != nil)
	if err != nil {
		return PatchManifest{}, fmt.Errorf("read component changes: %w", err)
	}

	if len(changes) > maxComponentFiles {
		return PatchManifest{}, fmt.Errorf("too many component files")
	}

	manifest := PatchManifest{
		FormatVersion: 2,
		FromVersion:   plan.FromTag,
		ToVersion:     plan.ToTag,
		Files:         make([]PatchFile, 0, len(changes)),
		Target:        target,
	}

	blobs := make(map[string]componentBlob)
	var totalSize int64

	for _, change := range changes {
		manifest.Files = append(
			manifest.Files,
			PatchFile{
				Path:   change.Path,
				Status: change.Status,
				SHA256: change.SHA256,
			},
		)

		if change.Status == "M" || change.Status == "D" {
			if err := setSourceIdentityContext(ctx, &manifest.Files[len(manifest.Files)-1], plan.RepoPath, plan.FromCommit); err != nil {
				return PatchManifest{}, err
			}
		}

		if change.Status == "D" {
			continue
		}

		blob, err := inspectComponentBlobContext(ctx,
			plan.RepoPath,
			plan.ToCommit,
			change.Path,
		)
		if err != nil {
			return PatchManifest{}, fmt.Errorf(
				"target file %q: %w",
				change.Path,
				err,
			)
		}

		if blob.size > maxComponentFileSize ||
			totalSize > maxComponentTotalSize-blob.size {
			return PatchManifest{}, fmt.Errorf("component archive exceeds size limit")
		}

		totalSize += blob.size
		blobs[change.Path] = blob
		manifest.Files[len(manifest.Files)-1].Mode = uint32(blob.mode)
	}

	if input != nil {
		if configuredProtectedPath("composer.json", extra) || configuredProtectedPath("composer.lock", extra) || configuredProtectedPath("vendor", extra) {
			return PatchManifest{}, fmt.Errorf("Composer transition intersects protected deployment paths")
		}
		transition, files, vendorBlobs, cleanup, err := prepareVendorTransition(ctx, plan, *input, publicKey)
		if err != nil {
			return PatchManifest{}, err
		}
		defer cleanup()
		manifest.Composer = &transition
		manifest.Files = append(manifest.Files, files...)
		if len(manifest.Files) > maxComponentFiles {
			return PatchManifest{}, fmt.Errorf("too many component files")
		}
		for name, blob := range vendorBlobs {
			if _, ok := blobs[name]; ok || blob.size > maxComponentTotalSize-totalSize {
				return PatchManifest{}, fmt.Errorf("vendor file conflict or size limit exceeded")
			}
			blobs[name] = blob
			totalSize += blob.size
		}
	}
	if err := ValidateProtectedManifest(manifest, extra); err != nil {
		return PatchManifest{}, fmt.Errorf("invalid component manifest: %w", err)
	}

	dir := filepath.Dir(outputPath)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return PatchManifest{}, fmt.Errorf("create output directory: %w", err)
	}

	tmp, err := os.CreateTemp(dir, ".component-*.tar.gz")
	if err != nil {
		return PatchManifest{}, fmt.Errorf("create temporary archive: %w", err)
	}

	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)

	if err := writeComponentArchiveContext(ctx,
		tmp,
		plan.RepoPath,
		manifest,
		blobs,
	); err != nil {
		_ = tmp.Close()
		return PatchManifest{}, fmt.Errorf("write component archive: %w", err)
	}

	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return PatchManifest{}, fmt.Errorf("sync component archive: %w", err)
	}

	if err := tmp.Close(); err != nil {
		return PatchManifest{}, fmt.Errorf("close component archive: %w", err)
	}

	if _, err := ReadVerifiedPatchManifestContext(ctx, tmpPath); err != nil {
		return PatchManifest{}, fmt.Errorf("verify component archive: %w", err)
	}

	if err := ctx.Err(); err != nil {
		return PatchManifest{}, err
	}
	// Publish only when the destination does not exist.
	if err := os.Link(tmpPath, outputPath); err != nil {
		return PatchManifest{}, fmt.Errorf(
			"publish component archive: %w",
			err,
		)
	}

	return manifest, nil
}

func writeComponentArchive(
	output *os.File,
	repoPath string,
	manifest PatchManifest,
	blobs map[string]componentBlob,
) error {
	return writeComponentArchiveContext(context.Background(), output, repoPath, manifest, blobs)
}

func writeComponentArchiveContext(ctx context.Context, output *os.File, repoPath string, manifest PatchManifest, blobs map[string]componentBlob) error {
	gz := gzip.NewWriter(output)
	tw := tar.NewWriter(gz)
	defer gz.Close()
	defer tw.Close()

	manifestData, err := json.MarshalIndent(
		manifest,
		"",
		"  ",
	)
	if err != nil {
		return err
	}

	if err := tw.WriteHeader(&tar.Header{
		Name: "manifest.json",
		Mode: 0644,
		Size: int64(len(manifestData)),
	}); err != nil {
		return err
	}

	if _, err := tw.Write(manifestData); err != nil {
		return err
	}

	for _, file := range manifest.Files {
		if file.Status == "D" {
			continue
		}

		blob := blobs[file.Path]

		if err := tw.WriteHeader(&tar.Header{
			Name: "files/" + file.Path,
			Mode: blob.mode,
			Size: blob.size,
		}); err != nil {
			return err
		}

		var hash string
		var err error
		if blob.preparedRoot != "" {
			hash, err = writePreparedVendorBlob(ctx, tw, blob)
		} else {
			hash, err = writeGitBlobContext(ctx, tw, repoPath, blob)
		}
		if err != nil {
			return fmt.Errorf(
				"archive file %q: %w",
				file.Path,
				err,
			)
		}

		if hash != file.SHA256 {
			return fmt.Errorf(
				"Git blob hash mismatch for %q",
				file.Path,
			)
		}
	}

	if err := tw.Close(); err != nil {
		return fmt.Errorf("close tar writer: %w", err)
	}

	if err := gz.Close(); err != nil {
		return fmt.Errorf("close gzip writer: %w", err)
	}

	return nil
}

// inspectComponentBlob rejects Git symlinks,
// submodules, and unsupported entry modes.
func inspectComponentBlob(
	repoPath, commit, path string,
) (componentBlob, error) {
	return inspectComponentBlobContext(context.Background(), repoPath, commit, path)
}

func inspectComponentBlobContext(ctx context.Context, repoPath, commit, path string) (componentBlob, error) {
	if !validPatchPath(path) {
		return componentBlob{}, fmt.Errorf(
			"unsafe path %q",
			path,
		)
	}

	output, err := gitOutput(ctx, repoPath,
		"ls-tree",
		"-z",
		commit,
		"--",
		":(literal)"+path,
	)
	if err != nil {
		return componentBlob{}, fmt.Errorf(
			"git ls-tree: %w",
			err,
		)
	}

	if len(output) == 0 {
		return componentBlob{}, fmt.Errorf(
			"Git entry not found: %q",
			path,
		)
	}

	entries := strings.Split(
		strings.TrimSuffix(string(output), "\x00"),
		"\x00",
	)

	if len(entries) != 1 {
		return componentBlob{}, fmt.Errorf(
			"ambiguous Git entry for %q",
			path,
		)
	}

	fields := strings.SplitN(entries[0], "\t", 2)
	if len(fields) != 2 || fields[1] != path {
		return componentBlob{}, fmt.Errorf(
			"unexpected Git path for %q",
			path,
		)
	}

	meta := strings.Fields(fields[0])
	if len(meta) != 3 || meta[1] != "blob" {
		return componentBlob{}, fmt.Errorf(
			"entry is not a Git blob: %q",
			path,
		)
	}

	var mode int64

	switch meta[0] {
	case "100644":
		mode = 0644

	case "100755":
		mode = 0755

	default:
		return componentBlob{}, fmt.Errorf(
			"unsupported Git mode %s for %q",
			meta[0],
			path,
		)
	}

	sizeOutput, err := gitOutput(ctx, repoPath,
		"cat-file",
		"-s",
		meta[2],
	)
	if err != nil {
		return componentBlob{}, fmt.Errorf(
			"read Git blob size: %w",
			err,
		)
	}

	size, err := strconv.ParseInt(
		strings.TrimSpace(string(sizeOutput)),
		10,
		64,
	)

	if err != nil || size < 0 {
		return componentBlob{}, fmt.Errorf(
			"invalid Git blob size for %q",
			path,
		)
	}

	return componentBlob{
		objectID: meta[2],
		size:     size,
		mode:     mode,
	}, nil
}

// writeGitBlob streams one Git blob into the archive.
// A failed or incomplete read terminates the Git process.
func writeGitBlob(
	target io.Writer,
	repoPath string,
	blob componentBlob,
) (string, error) {
	return writeGitBlobContext(context.Background(), target, repoPath, blob)
}

func writeGitBlobContext(parent context.Context, target io.Writer, repoPath string, blob componentBlob) (string, error) {
	ctx, cancel := context.WithTimeout(parent, 10*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(
		ctx,
		"git",
		"cat-file",
		"blob",
		blob.objectID,
	)
	cmd.Dir = repoPath
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "GIT_NO_LAZY_FETCH=1", "GIT_OPTIONAL_LOCKS=0")

	var stderr boundedGitStderr
	cmd.Stderr = &stderr
	cmd.WaitDelay = 5 * time.Second

	source, err := cmd.StdoutPipe()
	if err != nil {
		return "", fmt.Errorf(
			"open Git blob stream: %w",
			err,
		)
	}

	if err := cmd.Start(); err != nil {
		return "", fmt.Errorf(
			"start Git blob reader: %w",
			err,
		)
	}

	stopClose := context.AfterFunc(ctx, func() { _ = source.Close() })
	defer stopClose()
	hasher := sha256.New()
	writer := io.MultiWriter(target, hasher)

	written, copyErr := io.CopyN(
		writer,
		source,
		blob.size,
	)

	var extra [1]byte
	var extraCount int
	var extraErr error

	if copyErr == nil {
		extraCount, extraErr = source.Read(extra[:])
	}

	// Stop the child process if reading or writing failed.
	// This must happen before Wait().
	if copyErr != nil ||
		extraCount != 0 ||
		(extraErr != nil && extraErr != io.EOF) {

		_ = source.Close()

		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
	}

	waitErr := cmd.Wait()

	if copyErr != nil {
		return "", fmt.Errorf(
			"copy Git blob: %w",
			copyErr,
		)
	}

	if written != blob.size {
		return "", fmt.Errorf(
			"Git blob size mismatch: expected %d, got %d",
			blob.size,
			written,
		)
	}

	if extraCount != 0 {
		return "", fmt.Errorf(
			"Git blob contains unexpected extra data",
		)
	}

	if extraErr != nil && extraErr != io.EOF {
		return "", fmt.Errorf(
			"read Git blob trailer: %w",
			extraErr,
		)
	}

	if waitErr != nil {
		return "", fmt.Errorf(
			"Git blob reader failed: %s: %w",
			strings.TrimSpace(stderr.String()),
			waitErr,
		)
	}

	return hex.EncodeToString(
		hasher.Sum(nil),
	), nil
}

// boundedGitStderr keeps diagnostic output separate from binary stdout and
// consumes excess stderr without allowing an unbounded allocation.
type boundedGitStderr struct {
	data []byte
}

func (b *boundedGitStderr) Write(p []byte) (int, error) {
	const limit = 16 << 10
	n := len(p)
	if remaining := limit - len(b.data); remaining > 0 {
		if len(p) > remaining {
			p = p[:remaining]
		}
		b.data = append(b.data, p...)
	}
	return n, nil
}

func (b *boundedGitStderr) String() string { return string(b.data) }
