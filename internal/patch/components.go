package patch

import "fmt"

type ComponentChange struct {
	Name        string
	FromVersion string
	ToVersion   string
}

func GetChangedComponents(
	manifests []Manifest,
) ([]ComponentChange, error) {

	from, to, err := SelectReleasePair(manifests)
	if err != nil {
		return nil, fmt.Errorf("select releases: %w", err)
	}

	components := []ComponentChange{
		{"baadbaan",
			from.PackageVersion.Baadbaan,
			to.PackageVersion.Baadbaan},

		{"technical",
			from.PackageVersion.Technical,
			to.PackageVersion.Technical},

		{"docker",
			from.PackageVersion.Docker,
			to.PackageVersion.Docker},

		{"toolbox",
			from.PackageVersion.Toolbox,
			to.PackageVersion.Toolbox},

		{"discovery",
			from.PackageVersion.Discovery,
			to.PackageVersion.Discovery},
	}

	changes := make([]ComponentChange, 0, len(components))

	for _, component := range components {
		if component.FromVersion != component.ToVersion {
			changes = append(changes, component)
		}
	}

	return changes, nil
}
