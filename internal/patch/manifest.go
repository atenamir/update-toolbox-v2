package patch

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
)

type Manifest struct {
	Version        string         `json:"version"`
	PackageVersion PackageVersion `json:"package_version"`
}

type PackageVersion struct {
	Baadbaan  string `json:"baadbaan"`
	Technical string `json:"technical"`
	Docker    string `json:"docker"`
	Toolbox   string `json:"toolbox"`
	Discovery string `json:"discovery"`
}

// LoadManifest reads all releases from package.json.
func LoadManifest(filePath string) ([]Manifest, error) {
	data, err := os.ReadFile(filePath)
	if err != nil {
		return nil, fmt.Errorf("read manifest %q: %w", filePath, err)
	}

	var manifests []Manifest

	if err := json.Unmarshal(data, &manifests); err != nil {
		return nil, fmt.Errorf("parse manifest %q: %w", filePath, err)
	}

	if err := ValidateManifest(manifests); err != nil {
		return nil, err
	}

	return manifests, nil
}

// ValidateManifest validates the last two releases used for patch creation.
func ValidateManifest(manifests []Manifest) error {
	if len(manifests) < 2 {
		return fmt.Errorf(
			"manifest requires at least 2 releases, got %d",
			len(manifests),
		)
	}

	var errorsFound []string

	for i := len(manifests) - 2; i < len(manifests); i++ {
		manifest := manifests[i]

		if strings.TrimSpace(manifest.Version) == "" {
			errorsFound = append(
				errorsFound,
				fmt.Sprintf("release %d: version is required", i+1),
			)
		}

		components := []struct {
			name    string
			version string
		}{
			{"baadbaan", manifest.PackageVersion.Baadbaan},
			{"technical", manifest.PackageVersion.Technical},
			{"docker", manifest.PackageVersion.Docker},
			{"toolbox", manifest.PackageVersion.Toolbox},
			{"discovery", manifest.PackageVersion.Discovery},
		}

		for _, component := range components {
			if strings.TrimSpace(component.version) == "" {
				errorsFound = append(
					errorsFound,
					fmt.Sprintf(
						"release %d: package_version.%s is required",
						i+1,
						component.name,
					),
				)
			}
		}
	}

	if len(errorsFound) > 0 {
		return fmt.Errorf(
			"invalid manifest:\n%s",
			strings.Join(errorsFound, "\n"),
		)
	}

	from := manifests[len(manifests)-2]
	to := manifests[len(manifests)-1]

	if from.Version == to.Version {
		return fmt.Errorf("source and target versions must be different")
	}

	return nil
}

// SelectReleasePair returns the last two releases,
// matching the selection behavior of Update Toolbox V1.
func SelectReleasePair(manifests []Manifest) (Manifest, Manifest, error) {
	if err := ValidateManifest(manifests); err != nil {
		return Manifest{}, Manifest{}, err
	}

	from := manifests[len(manifests)-2]
	to := manifests[len(manifests)-1]

	return from, to, nil
}
