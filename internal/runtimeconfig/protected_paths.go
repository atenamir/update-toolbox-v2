package runtimeconfig

import (
	"fmt"
	"path"
	"strings"
)

// ProtectedPaths are additive trusted deployment restrictions. An archive
// cannot supply or remove them; the patch package enforces its own baseline.
func (c Config) validateProtectedPaths() error {
	for component, entries := range c.ProtectedPaths {
		switch component {
		case "baadbaan", "technical", "docker", "toolbox", "discovery":
		default:
			return fmt.Errorf("unknown protected_paths component %q", component)
		}
		if len(entries) > 1024 {
			return fmt.Errorf("too many protected paths for %q", component)
		}
		seen := map[string]bool{}
		for _, entry := range entries {
			if entry == "" || entry == "." || entry == ".." ||
				strings.HasPrefix(entry, "/") || strings.HasPrefix(entry, "../") ||
				path.Clean(entry) != entry || strings.ContainsAny(entry, "\\:\x00\r\n*?<>|\"") {
				return fmt.Errorf("invalid protected path for %q: %q", component, entry)
			}
			for _, part := range strings.Split(entry, "/") {
				if strings.TrimRight(part, " .") != part {
					return fmt.Errorf("ambiguous protected path for %q: %q", component, entry)
				}
			}
			key := strings.ToLower(entry)
			if seen[key] {
				return fmt.Errorf("duplicate protected path for %q: %q", component, entry)
			}
			seen[key] = true
		}
	}
	return nil
}

// AllProtectedPaths is used by standalone laboratory patches, whose
// component identity cannot be independently established from a bundle.
func (c Config) AllProtectedPaths() []string {
	var result []string
	for _, component := range []string{"baadbaan", "technical", "docker", "toolbox", "discovery"} {
		result = append(result, c.ProtectedPaths[component]...)
	}
	return result
}
