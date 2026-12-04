package runtimeconfig

import (
	"fmt"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// ServiceInventory is trusted deployment data, not patch-controlled content.
// Paths refer to host-visible files, never guessed container paths. Database
// credentials are provided using an environment variable, not plaintext JSON.
type ServiceInventory struct {
	StorageApp      string `json:"storage_app"`
	ComposeFile     string `json:"compose_file"`
	DatabaseService string `json:"database_service"`
	DatabaseHost    string `json:"database_host"`
	DatabasePort    string `json:"database_port"`
	DatabaseName    string `json:"database_name"`
	DatabaseUser    string `json:"database_user"`
	PasswordEnv     string `json:"password_env"`
}

var validInventoryName = regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9_-]*$`)
var validPasswordEnv = regexp.MustCompile(`^[A-Z][A-Z0-9_]*$`)

func (c Config) validateServiceInventory() error {
	for component, service := range c.Services {
		if component != "baadbaan" && component != "technical" {
			return fmt.Errorf("unsupported Docker service inventory %q", component)
		}
		for label, value := range map[string]string{
			"storage_app":  service.StorageApp,
			"compose_file": service.ComposeFile,
		} {
			absolute := filepath.IsAbs(value)
			if c.Target.OS != "windows" {
				absolute = path.IsAbs(value) && !strings.Contains(value, "\\")
			}
			if !absolute {
				return fmt.Errorf("%s for %q must be an absolute host path", label, component)
			}
		}
		for label, value := range map[string]string{
			"database_service": service.DatabaseService,
			"database_name":    service.DatabaseName,
			"database_user":    service.DatabaseUser,
		} {
			if !validInventoryName.MatchString(value) {
				return fmt.Errorf("invalid %s for %q", label, component)
			}
		}
		if service.DatabaseHost == "" || strings.ContainsAny(service.DatabaseHost, " \t\r\n\x00") ||
			strings.HasPrefix(service.DatabaseHost, "-") {
			return fmt.Errorf("invalid database_host for %q", component)
		}
		port, err := strconv.Atoi(service.DatabasePort)
		if err != nil || port < 1 || port > 65535 {
			return fmt.Errorf("invalid database_port for %q", component)
		}
		if !validPasswordEnv.MatchString(service.PasswordEnv) {
			return fmt.Errorf("invalid password_env for %q", component)
		}
	}
	return nil
}
