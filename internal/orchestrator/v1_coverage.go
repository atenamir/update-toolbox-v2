package orchestrator

// V1Coverage reports whether a config contains a named command slot for each
// source-reviewed V1 stage. It checks names only, not executable correctness,
// permissions, backup coordination or end-to-end equivalence.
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
	present := make(map[string]bool, len(configuredNames))
	for _, name := range configuredNames {
		present[name] = true
	}
	for _, stage := range expected {
		key := component + "." + stage.Name
		result.Required = append(result.Required, key)
		if !present[key] {
			result.Missing = append(result.Missing, key)
		}
	}
	result.Complete = len(result.Missing) == 0
	return result
}
