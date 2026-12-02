package runtimeconfig

import "fmt"

// Validate checks platform targeting without requiring a runtime configuration.
// It is used by patch manifest validation on the build machine and install host.
func (target Target) Validate() error {
	if !allowedOS[target.OS] {
		return fmt.Errorf("unsupported target OS %q", target.OS)
	}
	if !allowedArch[target.Arch] {
		return fmt.Errorf("unsupported target architecture %q", target.Arch)
	}
	if target.Distro != "" {
		if target.OS != "linux" || !validID.MatchString(target.Distro) {
			return fmt.Errorf("invalid Linux distribution %q", target.Distro)
		}
	}
	if target.Family != "" {
		if target.OS != "linux" || !validLinuxFamily(target.Family) {
			return fmt.Errorf("unsupported Linux family %q", target.Family)
		}
		if target.Distro != "" {
			family := linuxFamily(target.Distro, nil)
			if family != "" && family != target.Family {
				return fmt.Errorf("Linux distro %q conflicts with family %q", target.Distro, target.Family)
			}
		}
	}
	return nil
}
