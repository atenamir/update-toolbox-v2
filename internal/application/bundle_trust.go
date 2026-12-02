package application

import (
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
