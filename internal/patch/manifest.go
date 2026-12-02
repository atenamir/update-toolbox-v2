package patch

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"

	toolboxversion "github.com/atenamir/update-toolbox-v2/internal/version"
)

// Manifest represents one platform release.
// version + package_version structs.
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

// LoadManifest reads and validates the package release history.
func LoadManifest(filePath string) ([]Manifest, error) {
	if strings.TrimSpace(filePath) == "" {
		return nil, fmt.Errorf("manifest file path is required")
	}

	file, err := os.Open(filePath)
	if err != nil {
		return nil, fmt.Errorf(
			"read manifest %q: %w",
			filePath,
			err,
		)
	}

	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxManifestSize+1))
	if err != nil {
		return nil, fmt.Errorf("read manifest: %w", err)
	}
	if int64(len(data)) > maxManifestSize {
		return nil, fmt.Errorf("release manifest exceeds size limit")
	}

	var manifests []Manifest

	if err := json.Unmarshal(data, &manifests); err != nil {
		return nil, fmt.Errorf(
			"parse manifest %q: %w",
			filePath,
			err,
		)
	}

	if err := ValidateManifest(manifests); err != nil {
		return nil, fmt.Errorf(
			"validate manifest %q: %w",
			filePath,
			err,
		)
	}

	return manifests, nil
}

func ValidateManifest(manifests []Manifest) error {
	if len(manifests) < 2 {
		return fmt.Errorf(
			"manifest requires at least 2 releases, got %d",
			len(manifests),
		)
	}

	fromIndex := len(manifests) - 2
	toIndex := len(manifests) - 1

	var problems []string

	for _, index := range []int{fromIndex, toIndex} {
		release := manifests[index]
		releaseNumber := index + 1

		if strings.TrimSpace(release.Version) == "" {
			problems = append(
				problems,
				fmt.Sprintf(
					"release %d: version is required",
					releaseNumber,
				),
			)
		}

		components := []struct {
			name    string
			version string
		}{
			{"baadbaan", release.PackageVersion.Baadbaan},
			{"technical", release.PackageVersion.Technical},
			{"docker", release.PackageVersion.Docker},
			{"toolbox", release.PackageVersion.Toolbox},
			{"discovery", release.PackageVersion.Discovery},
		}

		for _, component := range components {
			if strings.TrimSpace(component.version) == "" {
				problems = append(
					problems,
					fmt.Sprintf(
						"release %d: package_version.%s is required",
						releaseNumber,
						component.name,
					),
				)
			}
		}
	}

	if len(problems) > 0 {
		return fmt.Errorf(
			"invalid manifest:\n%s",
			strings.Join(problems, "\n"),
		)
	}

	from := manifests[fromIndex]
	to := manifests[toIndex]

	// Validate the declared platform release transition.
	//
	// This is manifest-level validation only.
	// The first argument is deliberately the declared
	// source version, NOT a detected installed version.
	//
	// Actual installation checks must separately call
	// the version guard with the real installed version.
	if _, err := toolboxversion.ValidateTransition(
		from.Version,
		from.Version,
		to.Version,
		toolboxversion.TransitionPolicy{},
	); err != nil {
		return fmt.Errorf(
			"invalid release transition %q -> %q: %w",
			from.Version,
			to.Version,
			err,
		)
	}

	return nil
}

// SelectReleasePair returns the last two releases.
//
// This preserves the release-selection behavior of
// Update Toolbox V1.
func SelectReleasePair(
	manifests []Manifest,
) (Manifest, Manifest, error) {
	if err := ValidateManifest(manifests); err != nil {
		return Manifest{}, Manifest{}, err
	}

	last := len(manifests) - 1

	return manifests[last-1], manifests[last], nil
}
