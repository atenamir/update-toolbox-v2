package cmd

import "testing"

func TestSelfUpdateRecoveryTarget(t *testing.T) {
	for _, tc := range []struct {
		executable string
		recovery   bool
		previous   bool
		want       string
	}{
		{"/opt/toolbox/toolbox", false, false, "/opt/toolbox/toolbox"},
		{"/opt/toolbox/toolbox.previous", true, true, "/opt/toolbox/toolbox"},
		{"/opt/toolbox/toolbox.previous", false, true, ""},
		{"/opt/toolbox/toolbox.previous", true, false, ""},
		{"/opt/toolbox/toolbox", true, true, ""},
	} {
		got, err := selfUpdateTarget(tc.executable, tc.recovery, tc.previous)
		if got != tc.want || (err != nil) != (tc.want == "") {
			t.Fatalf("unexpected recovery target %q: %v", got, err)
		}
	}
}
