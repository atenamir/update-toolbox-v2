package patch

import "testing"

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
