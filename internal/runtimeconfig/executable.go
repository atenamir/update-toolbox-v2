package runtimeconfig

import (
	"fmt"
	"os"
	"strings"
)

// ExecutableFromEnv resolves one trusted operator-provided executable name.
// It never interprets arguments or invokes a shell. Built-in safety flags
// for Git and MariaDB stay in their respective adapters.
func ExecutableFromEnv(name, fallback string) (string, error) {
	value, ok := os.LookupEnv(name)
	if !ok {
		return fallback, nil
	}
	if strings.TrimSpace(value) != value || value == "" || strings.HasPrefix(value, "-") || strings.ContainsAny(value, "\x00\r\n") {
		return "", fmt.Errorf("invalid executable configured in %s", name)
	}
	return value, nil
}
