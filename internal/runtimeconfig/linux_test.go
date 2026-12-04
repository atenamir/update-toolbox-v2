package runtimeconfig

import "testing"

func TestParseOSReleaseFamilies(t *testing.T) {
	tests := []struct {
		name, input, distro, family, version string
	}{
		{"ubuntu", "ID=ubuntu\nID_LIKE=debian\nVERSION_ID=\"24.04\"\n", "ubuntu", "debian", "24.04"},
		{"debian", "NAME=Debian\nID=debian\nVERSION_ID=\"12\"\n", "debian", "debian", "12"},
		{"rhel", "ID=\"rhel\"\nID_LIKE=\"fedora\"\nVERSION_ID=9.4\n", "rhel", "rhel", "9.4"},
		{"rocky", "ID=rocky\nID_LIKE=\"rhel centos fedora\"\n", "rocky", "rhel", ""},
		{"alma", "ID=almalinux\nID_LIKE=\"rhel centos fedora\"\n", "almalinux", "rhel", ""},
		{"oracle", "ID=ol\nID_LIKE=\"fedora\"\n", "ol", "rhel", ""},
		{"suse", "ID=opensuse-leap\nID_LIKE=\"suse opensuse\"\n", "opensuse-leap", "suse", ""},
		{"alpine", "ID=alpine\n", "alpine", "alpine", ""},
		{"unknown", "ID=mydistro\n", "mydistro", "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := ParseOSRelease([]byte(tt.input))
			if h.Distro != tt.distro || h.Family != tt.family || h.VersionID != tt.version {
				t.Fatalf("got %#v, want distro=%q family=%q version=%q", h, tt.distro, tt.family, tt.version)
			}
		})
	}
}

func TestFamilyAndDistroCompatibility(t *testing.T) {
	host := Host{OS: "linux", Arch: "amd64", Distro: "rocky", Family: "rhel"}
	if err := Compatible(Target{OS: "linux", Arch: "amd64", Family: "rhel"}, host); err != nil {
		t.Fatalf("expected same family compatibility: %v", err)
	}
	if err := Compatible(Target{OS: "linux", Arch: "amd64", Family: "debian"}, host); err == nil {
		t.Fatal("expected mismatch for Debian-targeted patch")
	}
	if err := Compatible(Target{OS: "linux", Arch: "amd64", Distro: "rhel"}, host); err == nil {
		t.Fatal("exact RHEL target should not silently match Rocky")
	}
}

func TestRejectConflictingDistroFamily(t *testing.T) {
	c := Default()
	c.Target = Target{OS: "linux", Arch: "amd64", Distro: "ubuntu", Family: "rhel"}
	c.BackupDir = "/tmp"
	if err := c.Validate(); err == nil {
		t.Fatal("expected conflicting distro/family error")
	}
}

func TestGenericLinuxTargetAcrossFamilies(t *testing.T) {
	for _, family := range []string{"debian", "rhel", "suse", "alpine", "arch"} {
		for _, arch := range []string{"amd64", "arm64"} {
			host := Host{OS: "linux", Arch: arch, Family: family}
			if err := Compatible(Target{OS: "linux", Arch: arch}, host); err != nil {
				t.Fatalf("generic Linux target rejected %s/%s: %v", family, arch, err)
			}
			if err := Compatible(Target{OS: "windows", Arch: arch}, host); err == nil {
				t.Fatal("Windows target accepted on Linux")
			}
		}
	}
}
