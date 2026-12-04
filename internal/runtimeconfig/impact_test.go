package runtimeconfig

import (
	"reflect"
	"testing"
)

func TestAffectedComponentsTransitiveClosure(t *testing.T) {
	cfg := Default()
	cfg.AffectedComponents = map[string][]string{"docker": {"baadbaan", "technical"}, "baadbaan": {"discovery"}, "discovery": {"baadbaan"}}
	got, err := cfg.Affected([]string{"docker"})
	want := []string{"baadbaan", "technical", "docker", "discovery"}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v %v want %v", got, err, want)
	}
	cfg.AffectedComponents["docker"] = []string{"unknown"}
	if cfg.Validate() == nil {
		t.Fatal("unknown dependency accepted")
	}
}
