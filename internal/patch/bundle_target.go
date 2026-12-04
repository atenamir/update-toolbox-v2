package patch

import "github.com/atenamir/update-toolbox-v2/internal/runtimeconfig"

// bundleAndComponentTargetEqual enforces identical target constraints on the
// outer bundle and nested component, including nil-vs-non-nil distinctions.
func bundleAndComponentTargetEqual(bundle, component *runtimeconfig.Target) bool {
	if bundle == nil || component == nil {
		return bundle == nil && component == nil
	}
	return *bundle == *component
}
