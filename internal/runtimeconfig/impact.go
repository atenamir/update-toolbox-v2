package runtimeconfig

import "fmt"

var impactOrder = []string{"baadbaan", "technical", "docker", "toolbox", "discovery"}

func knownImpactComponent(name string) bool {
	for _, c := range impactOrder {
		if c == name {
			return true
		}
	}
	return false
}

func (c Config) validateAffectedComponents() error {
	for name, edges := range c.AffectedComponents {
		if !knownImpactComponent(name) {
			return fmt.Errorf("unknown impact component %q", name)
		}
		seen := map[string]bool{}
		for _, edge := range edges {
			if !knownImpactComponent(edge) || edge == name || seen[edge] {
				return fmt.Errorf("invalid impact edge %q -> %q", name, edge)
			}
			seen[edge] = true
		}
	}
	return nil
}

// Affected returns changed components plus the transitive impact closure.
// Impact edges describe service availability, not extra files to patch.
func (c Config) Affected(changed []string) ([]string, error) {
	if err := c.validateAffectedComponents(); err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	var visit func(string)
	visit = func(name string) {
		if seen[name] {
			return
		}
		seen[name] = true
		for _, edge := range c.AffectedComponents[name] {
			visit(edge)
		}
	}
	for _, name := range changed {
		if !knownImpactComponent(name) {
			return nil, fmt.Errorf("unknown changed component %q", name)
		}
		visit(name)
	}
	var result []string
	for _, name := range impactOrder {
		if seen[name] {
			result = append(result, name)
		}
	}
	return result, nil
}
