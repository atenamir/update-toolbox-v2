package runtimeconfig

import "testing"

func TestExecutableFromEnv(t *testing.T) {
	t.Setenv("TOOLBOX_TEST_BIN", "/opt/bin/my tool")
	if got, err := ExecutableFromEnv("TOOLBOX_TEST_BIN", "default"); err != nil || got != "/opt/bin/my tool" {
		t.Fatalf("unexpected executable %q: %v", got, err)
	}
	for _, bad := range []string{"", "-option", " tool", "tool\nother"} {
		t.Setenv("TOOLBOX_TEST_BIN", bad)
		if _, err := ExecutableFromEnv("TOOLBOX_TEST_BIN", "default"); err == nil {
			t.Fatalf("accepted invalid executable %q", bad)
		}
	}
}
