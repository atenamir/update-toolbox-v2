package application

import (
	"context"
	"strings"
	"testing"

	"github.com/atenamir/update-toolbox-v2/internal/patch"
	"github.com/atenamir/update-toolbox-v2/internal/runtimeconfig"
)

func TestIntegratedSelfUpdateRequiresExplicitCLICapability(t *testing.T) {
	cfg := runtimeconfig.Default()
	manifest := patch.BundleManifest{SelfUpdate: &patch.BundleSelfUpdate{}}
	component := patch.BundleComponent{Name: "toolbox", FromVersion: "1.0.0", ToVersion: "1.1.0"}
	_, err := prepareIntegratedSelfUpdate(context.Background(), cfg, manifest, t.TempDir(), component, nil)
	if err == nil || !strings.Contains(err.Error(), "independent CLI") {
		t.Fatalf("live service accepted integrated self-update: %v", err)
	}
}
