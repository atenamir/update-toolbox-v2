package patch

import (
	"fmt"
	"strings"
)

// A Git-only patch cannot prove the contents of a Composer vendor tree.
// Fail closed until the format carries a verified offline dependency artifact.
// V1 generated vendor diffs for lock changes; a successful dump-autoload
// command alone is not an equivalent implementation.
func requireSupportedDependencyChange(name string) error {
	path := strings.ToLower(name)
	for _, root := range []string{"", "baadbaan_new/", "services/technical-risk-micro-service/"} {
		if path == root+"composer.json" || path == root+"composer.lock" || path == root+"vendor" || strings.HasPrefix(path, root+"vendor/") {
			return fmt.Errorf("Composer dependency change %q requires a verified offline vendor artifact; this release format cannot produce one yet", name)
		}
	}
	return nil
}
