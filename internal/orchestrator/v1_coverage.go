package orchestrator

import "slices"

// V1Coverage checks the exact configured sequence of required command slots.
// It does not certify executable correctness or operational safety.
type V1Coverage struct {
	Component string   `json:"component"`
	Required  []string `json:"required"`
	Missing   []string `json:"missing"`
	Complete  bool     `json:"complete"`
}

func CheckV1Coverage(component string, configuredNames []string) V1Coverage {
	result := V1Coverage{Component: component}
	expected, ok := v1Stages[component]
	if !ok {
		return result
	}
	for _, stage := range expected {
		key := component + "." + stage.Name
		result.Required = append(result.Required, key)
		if !slices.Contains(configuredNames, key) {
			result.Missing = append(result.Missing, key)
		}
	}
	result.Complete = slices.Equal(result.Required, configuredNames)
	return result
}
