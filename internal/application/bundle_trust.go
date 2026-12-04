package application

import (
	"context"
	"fmt"

	"github.com/atenamir/update-toolbox-v2/internal/patch"
	"github.com/atenamir/update-toolbox-v2/internal/runtimeconfig"
)

// VerifyConfiguredBundleTrust verifies the signature against the digest
// returned by the same private snapshot inspection, not a second file read.
// Unsigned legacy bundles are permitted only when no trust key is configured.
func VerifyConfiguredBundleTrust(cfg runtimeconfig.Config, bundlePath, digest string) error {
	if cfg.BundlePublicKey == "" {
		if cfg.RequireBundleSignature {
			return fmt.Errorf("trusted bundle public key required")
		}
		return nil
	}
	signature, err := patch.ReadSignature(bundlePath + ".sig")
	if err != nil {
		return fmt.Errorf("read required detached signature: %w", err)
	}
	return patch.VerifyBundleSignature(digest, cfg.BundlePublicKey, signature)
}

// PreflightWithConfig authenticates the compressed snapshot before passing
// it to the archive parser. Both transports use this same trust boundary.
func (s Service) PreflightWithConfig(ctx context.Context, cfg runtimeconfig.Config, request PreflightRequest) (PreflightResult, error) {
	var zero PreflightResult
	if err := cfg.Validate(); err != nil {
		return zero, err
	}
	if cfg.BundlePublicKey == "" && !cfg.RequireBundleSignature {
		return s.preflight(ctx, request, cfg.ProtectedPaths)
	}
	snapshot, cleanup, err := patch.CaptureBundleSnapshotInContext(ctx, "", request.BundlePath)
	if err != nil {
		return zero, err
	}
	defer cleanup()
	digest, err := authenticateBundleSnapshot(ctx, cfg, request.BundlePath, snapshot)
	if err != nil {
		return zero, err
	}
	request.BundlePath = snapshot
	result, err := s.preflightSnapshot(ctx, request, cfg.ProtectedPaths)
	if err != nil {
		return zero, err
	}
	if result.ArtifactSHA256 != digest {
		return zero, fmt.Errorf("authenticated snapshot identity changed")
	}
	return result, nil
}

func authenticateBundleSnapshot(ctx context.Context, cfg runtimeconfig.Config, originalPath, snapshot string) (string, error) {
	digest, err := patch.HashBundleSnapshot(ctx, snapshot)
	if err != nil {
		return "", err
	}
	if err := VerifyConfiguredBundleTrust(cfg, originalPath, digest); err != nil {
		return "", err
	}
	return digest, nil
}
