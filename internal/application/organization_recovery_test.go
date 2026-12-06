package application

import (
	"github.com/atenamir/update-toolbox-v2/internal/organization"
	"testing"
)

func TestOrganizationRecoveryRequiresExactSnapshot(t *testing.T) {
	snapshot := func(v string) organization.Snapshot {
		return organization.Snapshot{Format: 1, OrganizationID: 1, Database: "lab", Tables: []organization.Table{{Name: "assets", Rows: [][][]byte{{[]byte(v)}}}}}
	}
	before, want := snapshot("old"), snapshot("new")
	if s, err := organizationRecoveryOutcome(want, want, before); err != nil || s != "target-verified" {
		t.Fatal(s, err)
	}
	if s, err := organizationRecoveryOutcome(before, want, before); err != nil || s != "safety-snapshot-verified" {
		t.Fatal(s, err)
	}
	if _, err := organizationRecoveryOutcome(snapshot("unknown"), want, before); err == nil {
		t.Fatal("unproven outcome accepted")
	}
}
