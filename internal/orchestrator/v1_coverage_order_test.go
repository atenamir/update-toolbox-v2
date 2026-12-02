package orchestrator

import (
	"slices"
	"testing"
)

func TestV1CoverageRequiresExactSequence(t *testing.T) {
	for _, component := range []string{"baadbaan", "technical", "docker", "toolbox", "discovery"} {
		t.Run(component, func(t *testing.T) {
			required := CheckV1Coverage(component, nil).Required
			if !CheckV1Coverage(component, required).Complete {
				t.Fatal("exact sequence rejected")
			}
			reversed := slices.Clone(required)
			slices.Reverse(reversed)
			duplicate := append(slices.Clone(required), required[0])
			extra := append(slices.Clone(required), component+".unexpected")
			for _, sequence := range [][]string{reversed, duplicate, extra, required[:len(required)-1]} {
				if CheckV1Coverage(component, sequence).Complete {
					t.Fatalf("unsafe sequence accepted: %v", sequence)
				}
			}
		})
	}
}
