package patch

import (
	"context"
	"errors"
	"io"
	"path/filepath"
	"testing"
)

func TestArchiveContextCancellationStopsDecodedReads(t *testing.T) {
	path := filepath.Join(t.TempDir(), "patch.tar.gz")
	if err := CreatePatchArchive(PatchManifest{FromVersion: "1.0.0", ToVersion: "1.1.0"}, "", path); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	stream, err := openBoundedArchiveContext(ctx, path, maxArchiveSize+maxTarOverheadBytes)
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	defer stream.Close()
	cancel()
	if _, err := io.Copy(io.Discard, stream.decoded); !errors.Is(err, context.Canceled) {
		t.Fatalf("decoded reads ignored cancellation: %v", err)
	}
	if _, err := ReadVerifiedPatchManifestContext(ctx, path); !errors.Is(err, context.Canceled) {
		t.Fatalf("patch verification ignored cancellation: %v", err)
	}
	if err := VerifyMultiComponentPackageContext(ctx, path, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("bundle verification ignored cancellation: %v", err)
	}
	if _, err := ExtractVerifiedMultiComponentPackageContext(ctx, path, filepath.Join(t.TempDir(), "never-publish"), nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("extraction ignored cancellation: %v", err)
	}
}
