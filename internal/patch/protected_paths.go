package patch

import (
	"fmt"
	"strings"
)

// protectedPatchPath is the non-overridable union of the V1 exclusions.
// Patches can also be applied independently of a bundle, so trusting a
// component label from an archive to relax these rules would be unsafe.
// Match nested deployment paths and case/Windows aliases conservatively.
func protectedPatchPath(name string) bool {
	parts := strings.Split(strings.ToLower(name), "/")
	for i, part := range parts {
		parts[i] = strings.TrimRight(part, " .")
		switch parts[i] {
		case ".env", "vmanager.json", ".git":
			return true
		}
	}
	normalized := strings.Join(parts, "/")
	for _, suffix := range []string{
		"bootstrap/cache/config.php",
		"bootstrap/cache/packages.php",
		"bootstrap/cache/services.php",
	} {
		if normalized == suffix || strings.HasSuffix(normalized, "/"+suffix) ||
			strings.HasPrefix(normalized, suffix+"/") || strings.Contains(normalized, "/"+suffix+"/") {
			return true
		}
	}
	return false
}

// portablePatchPath refuses ambiguous filesystem aliases rather than
// silently translating an archive path to a different on-disk name.
func portablePatchPath(name string) bool {
	for _, part := range strings.Split(name, "/") {
		if strings.TrimRight(part, " .") != part {
			return false
		}
		base := strings.ToUpper(strings.SplitN(part, ".", 2)[0])
		switch base {
		case "CON", "PRN", "AUX", "NUL", "COM1", "COM2", "COM3", "COM4", "COM5", "COM6", "COM7", "COM8", "COM9", "LPT1", "LPT2", "LPT3", "LPT4", "LPT5", "LPT6", "LPT7", "LPT8", "LPT9":
			return false
		}
		if strings.ContainsAny(part, "<>\"|?*") {
			return false
		}
		for _, r := range part {
			if r < 32 || r == 127 {
				return false
			}
		}
	}
	return true
}

// configuredProtectedPath matches an operator-defined exact path or subtree.
// Ancestor collisions are rejected too: a file may not replace a protected
// directory, even if the current installation does not yet contain it.
func configuredProtectedPath(name string, extra []string) bool {
	if protectedPatchPath(name) {
		return true
	}
	name = strings.ToLower(name)
	for _, entry := range extra {
		entry = strings.ToLower(entry)
		if name == entry || strings.HasPrefix(name, entry+"/") || strings.HasPrefix(entry, name+"/") {
			return true
		}
	}
	return false
}

// ValidateProtectedManifest adds local policy to the non-overridable baseline.
func ValidateProtectedManifest(manifest PatchManifest, extra []string) error {
	if err := ValidatePatchManifest(manifest); err != nil {
		return err
	}
	for _, file := range manifest.Files {
		if configuredProtectedPath(file.Path, extra) {
			return fmt.Errorf("configured protected patch path %q", file.Path)
		}
	}
	return nil
}
