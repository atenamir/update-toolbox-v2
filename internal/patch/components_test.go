package patch

import "testing"

func TestGetChangedComponents(t *testing.T) {
	releases := []Manifest{
		{
			Version: "v1.0.0",
			PackageVersion: PackageVersion{
				Baadbaan:  "1",
				Technical: "1",
				Docker:    "1",
				Toolbox:   "1",
				Discovery: "1",
			},
		},
		{
			Version: "v1.1.0",
			PackageVersion: PackageVersion{
				Baadbaan:  "2",
				Technical: "1",
				Docker:    "1",
				Toolbox:   "1",
				Discovery: "1",
			},
		},
		{
			Version: "v1.2.0",
			PackageVersion: PackageVersion{
				Baadbaan:  "3",
				Technical: "1",
				Docker:    "2",
				Toolbox:   "1",
				Discovery: "4",
			},
		},
	}

	changes, err := GetChangedComponents(releases)
	if err != nil {
		t.Fatal(err)
	}

	expected := []ComponentChange{
		{"baadbaan", "2", "3"},
		{"docker", "1", "2"},
		{"discovery", "1", "4"},
	}

	if len(changes) != len(expected) {
		t.Fatalf("got %d changes, want %d",
			len(changes), len(expected))
	}

	for i := range expected {
		if changes[i] != expected[i] {
			t.Fatalf("change %d: got %+v, want %+v",
				i, changes[i], expected[i])
		}
	}
}
