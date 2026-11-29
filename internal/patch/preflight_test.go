package patch

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCheckInstalledVersion(t *testing.T) {
	tests := []struct {
		name      string
		installed string
		from      string
		to        string
		wantErr   bool
	}{
		{
			name:      "matching version",
			installed: "v1.0.0\n",
			from:      "v1.0.0",
			to:        "v1.1.0",
		},
		{
			name:      "wrong installed version",
			installed: "v2.0.0",
			from:      "v1.0.0",
			to:        "v1.1.0",
			wantErr:   true,
		},
		{
			name:      "empty installed version",
			installed: "  \n",
			from:      "v1.0.0",
			to:        "v1.1.0",
			wantErr:   true,
		},
		{
			name:      "missing source version",
			installed: "v1.0.0",
			from:      "",
			to:        "v1.1.0",
			wantErr:   true,
		},
		{
			name:      "same source and target",
			installed: "v1.0.0",
			from:      "v1.0.0",
			to:        "v1.0.0",
			wantErr:   true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			versionFile := filepath.Join(
				t.TempDir(),
				"version.txt",
			)

			if err := os.WriteFile(
				versionFile,
				[]byte(tt.installed),
				0600,
			); err != nil {
				t.Fatal(err)
			}

			manifest := PatchManifest{
				FromVersion: tt.from,
				ToVersion:   tt.to,
			}

			err := CheckInstalledVersion(
				manifest,
				versionFile,
			)

			if (err != nil) != tt.wantErr {
				t.Fatalf(
					"error = %v, wantErr = %v",
					err,
					tt.wantErr,
				)
			}
		})
	}
}

func TestCheckInstalledVersionMissingFile(t *testing.T) {
	manifest := PatchManifest{
		FromVersion: "v1.0.0",
		ToVersion:   "v1.1.0",
	}

	versionFile := filepath.Join(
		t.TempDir(),
		"missing.txt",
	)

	err := CheckInstalledVersion(manifest, versionFile)
	if err == nil {
		t.Fatal("expected missing file error")
	}

	if !strings.Contains(err.Error(), "read installed version") {
		t.Fatalf("unexpected error: %v", err)
	}
}
