package patch

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	toolboxversion "github.com/atenamir/update-toolbox-v2/internal/version"
)

// writeVersionFile creates a temporary installed-version file.
// Tests never modify real installation files.
func writeVersionFile(t *testing.T, name, value string) string {
	t.Helper()

	path := filepath.Join(t.TempDir(), name)

	if err := os.WriteFile(path, []byte(value), 0600); err != nil {
		t.Fatal(err)
	}

	return path
}

func TestCheckInstalledVersion(t *testing.T) {
	tests := []struct {
		name      string
		installed string
		from      string
		to        string
		wantError error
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
			wantError: toolboxversion.ErrInstalledMismatch,
		},
		{
			name:      "empty installed version",
			installed: "  \n",
			from:      "v1.0.0",
			to:        "v1.1.0",
			wantError: toolboxversion.ErrInvalidVersion,
		},
		{
			name:      "missing source version",
			installed: "v1.0.0",
			from:      "",
			to:        "v1.1.0",
			wantError: nil, // Checked separately below.
		},
		{
			name:      "same source and target",
			installed: "v1.0.0",
			from:      "v1.0.0",
			to:        "v1.0.0",
			wantError: toolboxversion.ErrSameVersion,
		},
		{
			name:      "numeric ordering is not lexicographic",
			installed: "v1.9.0",
			from:      "v1.9.0",
			to:        "v1.10.0",
		},
		{
			name:      "downgrade rejected",
			installed: "v2.0.0",
			from:      "v2.0.0",
			to:        "v1.99.0",
			wantError: toolboxversion.ErrDowngrade,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			versionFile := writeVersionFile(
				t,
				"version.txt",
				tt.installed,
			)

			manifest := PatchManifest{
				FromVersion: tt.from,
				ToVersion:   tt.to,
			}

			err := CheckInstalledVersion(manifest, versionFile)

			if tt.from == "" {
				if err == nil {
					t.Fatal("expected missing source version error")
				}
				return
			}

			if tt.wantError != nil {
				if !errors.Is(err, tt.wantError) {
					t.Fatalf(
						"error = %v, want %v",
						err,
						tt.wantError,
					)
				}
				return
			}

			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}

func TestCheckInstalledVersionReturnsTypedPolicyErrors(t *testing.T) {
	versionFile := writeVersionFile(
		t,
		"version.txt",
		"2.0.0",
	)

	manifest := PatchManifest{
		FromVersion: "2.0.0",
		ToVersion:   "1.0.0",
	}

	err := CheckInstalledVersion(manifest, versionFile)

	if !errors.Is(err, toolboxversion.ErrDowngrade) {
		t.Fatalf(
			"error = %v, want ErrDowngrade",
			err,
		)
	}
}

func TestCheckInstalledVersionExplicitSameVersionPolicy(t *testing.T) {
	versionFile := writeVersionFile(
		t,
		"version.txt",
		"1.0.0",
	)

	manifest := PatchManifest{
		FromVersion: "1.0.0",
		ToVersion:   "v1.0.0",
	}

	transition, err := CheckInstalledVersionWithPolicy(
		manifest,
		versionFile,
		toolboxversion.TransitionPolicy{
			Scheme:    toolboxversion.SchemeSemVer,
			AllowSame: true,
		},
	)
	if err != nil {
		t.Fatal(err)
	}

	if transition.Change != toolboxversion.ChangeSame {
		t.Fatalf(
			"change = %q, want %q",
			transition.Change,
			toolboxversion.ChangeSame,
		)
	}
}

// A valid bundle must have ordered upgrades and
// an explicit version policy for each changed component.
func TestCheckInstalledComponentVersions(t *testing.T) {
	baadbaanFile := writeVersionFile(
		t,
		"baadbaan.version",
		"v20.1.23",
	)

	technicalFile := writeVersionFile(
		t,
		"technical.version",
		"v20.1.16",
	)

	manifest := BundleManifest{
		Components: []BundleComponent{
			{
				Name:        "baadbaan",
				FromVersion: "v20.1.23",
				ToVersion:   "v20.1.24",
			},
			{
				Name:        "technical",
				FromVersion: "v20.1.16",
				ToVersion:   "v20.1.17",
			},
		},
	}

	versionFiles := map[string]string{
		"baadbaan":  baadbaanFile,
		"technical": technicalFile,
	}

	policies := map[string]toolboxversion.TransitionPolicy{
		"baadbaan": {
			Scheme: toolboxversion.SchemeSemVer,
		},
		"technical": {
			Scheme: toolboxversion.SchemeSemVer,
		},
	}

	if err := CheckInstalledComponentVersions(
		manifest,
		versionFiles,
		policies,
	); err != nil {
		t.Fatal(err)
	}
}

// The package itself is a valid upgrade, but
// its source does not match the installed version.
func TestCheckInstalledComponentVersionsRejectsWrongSource(t *testing.T) {
	versionFile := writeVersionFile(
		t,
		"baadbaan.version",
		"v20.1.22",
	)

	manifest := BundleManifest{
		Components: []BundleComponent{
			{
				Name:        "baadbaan",
				FromVersion: "v20.1.23",
				ToVersion:   "v20.1.24",
			},
		},
	}

	err := CheckInstalledComponentVersions(
		manifest,
		map[string]string{
			"baadbaan": versionFile,
		},
		map[string]toolboxversion.TransitionPolicy{
			"baadbaan": {
				Scheme: toolboxversion.SchemeSemVer,
			},
		},
	)

	if !errors.Is(err, toolboxversion.ErrInstalledMismatch) {
		t.Fatalf(
			"error = %v, want ErrInstalledMismatch",
			err,
		)
	}
}

// Different opaque tags must NOT be assumed to
// represent a safe upgrade.
func TestCheckInstalledComponentVersionsRejectsUnorderedTags(t *testing.T) {
	versionFile := writeVersionFile(
		t,
		"baadbaan.version",
		"release-a",
	)

	manifest := BundleManifest{
		Components: []BundleComponent{
			{
				Name:        "baadbaan",
				FromVersion: "release-a",
				ToVersion:   "release-b",
			},
		},
	}

	err := CheckInstalledComponentVersions(
		manifest,
		map[string]string{
			"baadbaan": versionFile,
		},
		map[string]toolboxversion.TransitionPolicy{
			"baadbaan": {
				Scheme:         toolboxversion.SchemeOpaque,
				AllowUnordered: true,
			},
		},
	)

	if !errors.Is(err, toolboxversion.ErrUnorderedVersion) {
		t.Fatalf(
			"error = %v, want ErrUnorderedVersion",
			err,
		)
	}
}

func TestCheckInstalledComponentVersionsRejectsMissingPolicy(t *testing.T) {
	versionFile := writeVersionFile(
		t,
		"baadbaan.version",
		"v1.0.0",
	)

	manifest := BundleManifest{
		Components: []BundleComponent{
			{
				Name:        "baadbaan",
				FromVersion: "v1.0.0",
				ToVersion:   "v1.1.0",
			},
		},
	}

	err := CheckInstalledComponentVersions(
		manifest,
		map[string]string{
			"baadbaan": versionFile,
		},
		map[string]toolboxversion.TransitionPolicy{},
	)

	if err == nil {
		t.Fatal("expected missing policy error")
	}
}

func TestCheckInstalledComponentVersionsRejectsDuplicateComponent(t *testing.T) {
	versionFile := writeVersionFile(
		t,
		"baadbaan.version",
		"v1.0.0",
	)

	manifest := BundleManifest{
		Components: []BundleComponent{
			{
				Name:        "baadbaan",
				FromVersion: "v1.0.0",
				ToVersion:   "v1.1.0",
			},
			{
				Name:        "baadbaan",
				FromVersion: "v1.0.0",
				ToVersion:   "v1.1.0",
			},
		},
	}

	err := CheckInstalledComponentVersions(
		manifest,
		map[string]string{
			"baadbaan": versionFile,
		},
		map[string]toolboxversion.TransitionPolicy{
			"baadbaan": {
				Scheme: toolboxversion.SchemeSemVer,
			},
		},
	)

	if err == nil {
		t.Fatal("expected duplicate component error")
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

	if !errors.Is(err, os.ErrNotExist) {
		t.Fatalf(
			"error = %v, want os.ErrNotExist",
			err,
		)
	}
}
