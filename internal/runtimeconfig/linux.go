package runtimeconfig

import "strings"

// ParseOSRelease reads the standard ID, ID_LIKE and VERSION_ID fields from an
// os-release document. It does not execute or source the file as a shell script.
func ParseOSRelease(data []byte) Host {
	values := map[string]string{}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		parts := strings.SplitN(line, "=", 2)
		if len(parts) != 2 {
			continue
		}
		key := strings.TrimSpace(parts[0])
		if key != "ID" && key != "ID_LIKE" && key != "VERSION_ID" {
			continue
		}
		value := strings.TrimSpace(parts[1])
		if len(value) >= 2 && (value[0] == '"' && value[len(value)-1] == '"' || value[0] == '\'' && value[len(value)-1] == '\'') {
			value = value[1 : len(value)-1]
		}
		values[key] = value
	}
	h := Host{}
	if id := strings.ToLower(values["ID"]); validID.MatchString(id) {
		h.Distro = id
	}
	if version := values["VERSION_ID"]; version != "" && len(version) <= 128 && !strings.ContainsAny(version, "\x00\r\n") {
		h.VersionID = version
	}
	h.Family = linuxFamily(h.Distro, strings.Fields(strings.ToLower(values["ID_LIKE"])))
	return h
}

// linuxFamily uses the distro identity first, then standardized ID_LIKE
// ancestry. An unfamiliar distro remains unknown: guessing would be unsafe.
func linuxFamily(id string, like []string) string {
	switch id {
	case "debian", "ubuntu", "linuxmint", "pop", "raspbian", "kali":
		return "debian"
	case "rhel", "redhat", "centos", "rocky", "almalinux", "ol", "oracle", "fedora", "amzn":
		return "rhel"
	case "sles", "suse", "opensuse", "opensuse-leap", "opensuse-tumbleweed":
		return "suse"
	case "alpine":
		return "alpine"
	case "arch", "manjaro", "endeavouros":
		return "arch"
	}
	for _, token := range like {
		switch token {
		case "debian", "ubuntu":
			return "debian"
		case "rhel", "fedora", "centos":
			return "rhel"
		case "suse", "sles", "opensuse":
			return "suse"
		case "arch":
			return "arch"
		case "alpine":
			return "alpine"
		}
	}
	return ""
}
func validLinuxFamily(family string) bool {
	switch family {
	case "debian", "rhel", "suse", "alpine", "arch":
		return true
	default:
		return false
	}
}
