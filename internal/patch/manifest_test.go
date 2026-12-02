package patch

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	toolboxversion "github.com/atenamir/update-toolbox-v2/internal/version"
)

func TestSelectReleasePair(t *testing.T) {
	versions := []Manifest{
		{
			Version: "v1.0.0",
			PackageVersion: PackageVersion{
				Baadbaan: "1", Technical: "1",
				Docker: "1", Toolbox: "1", Discovery: "1",
			},
		},
		{
			Version: "v1.1.0",
			PackageVersion: PackageVersion{
				Baadbaan: "2", Technical: "1",
				Docker: "1", Toolbox: "1", Discovery: "1",
			},
		},
		{
			Version: "v1.2.0",
			PackageVersion: PackageVersion{
				Baadbaan: "3", Technical: "1",
				Docker: "1", Toolbox: "1", Discovery: "1",
			},
		},
	}

	from, to, err := SelectReleasePair(versions)
	if err != nil {
		t.Fatal(err)
	}

	if from.Version != "v1.1.0" || to.Version != "v1.2.0" {
		t.Fatalf("unexpected releases: %s -> %s", from.Version, to.Version)
	}
}

func TestValidateManifestRejectsPlatformDowngrade(t *testing.T) {
	versions := []Manifest{
		{
			Version: "v2.0.0",
			PackageVersion: PackageVersion{
				Baadbaan: "2", Technical: "2", Docker: "2", Toolbox: "2", Discovery: "2",
			},
		},
		{
			Version: "v1.9.0",
			PackageVersion: PackageVersion{
				Baadbaan: "1", Technical: "2", Docker: "2", Toolbox: "2", Discovery: "2",
			},
		},
	}
	if err := ValidateManifest(versions); !errors.Is(err, toolboxversion.ErrDowngrade) {
		t.Fatalf("error = %v, want ErrDowngrade", err)
	}
}

func TestValidateManifestUsesNumericVersionOrdering(t *testing.T) {
	versions := []Manifest{
		{
			Version: "v1.9.0",
			PackageVersion: PackageVersion{
				Baadbaan: "1", Technical: "1", Docker: "1", Toolbox: "1", Discovery: "1",
			},
		},
		{
			Version: "v1.10.0",
			PackageVersion: PackageVersion{
				Baadbaan: "2", Technical: "1", Docker: "1", Toolbox: "1", Discovery: "1",
			},
		},
	}
	if err := ValidateManifest(versions); err != nil {
		t.Fatal(err)
	}
}

func TestLoadManifestRejectsOversizeInput(t *testing.T) {
	path := filepath.Join(t.TempDir(), "package.json")
	if err := os.WriteFile(path, make([]byte, maxManifestSize+1), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadManifest(path); err == nil {
		t.Fatal("oversized release manifest accepted")
	}
}
