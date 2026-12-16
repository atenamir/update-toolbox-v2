package organization

import "testing"

func TestV1CatalogAndTenantValidation(t *testing.T) {
	if len(Catalog()) != 110 {
		t.Fatalf("unexpected V1 coverage %d", len(Catalog()))
	}
	if _, ok := catalog["factor_categories"]; ok {
		t.Fatal("removed factor_categories table remains in the current schema catalog")
	}
	if got := catalog["factors"].Predicate; got != "organization_id = ?" {
		t.Fatalf("factors must use its post-migration tenant column, got %q", got)
	}
	for _, bad := range []string{"0", "-1", "1,2", "1 OR 1=1", "../1", " 1"} {
		if _, err := ParseID(bad); err == nil {
			t.Fatalf("unsafe ID accepted: %q", bad)
		}
	}
	if _, _, err := Select([]string{"users"}, []string{"users"}); err == nil {
		t.Fatal("shared user mutation accepted")
	}
	if _, _, err := Select([]string{"section"}, []string{"post"}); err == nil {
		t.Fatal("unapproved table mutation accepted")
	}
	rules, write, err := Select([]string{"section", "domain"}, []string{"section"})
	if err != nil || len(rules) != 2 || !write["section"] || write["domain"] {
		t.Fatalf("unexpected selected scope %v %v %v", rules, write, err)
	}
}

func TestRequiredOrganizationRestoreRules(t *testing.T) {
	for _, table := range []string{
		"asset_categorization_services", "mga_outcome_criteria_asset",
		"mga_outcome_criteria_threat", "request_asset", "users_info", "user_organization",
	} {
		rule, ok := catalog[table]
		if !ok || rule.Predicate == "" {
			t.Fatalf("missing tenant rule for %s", table)
		}
	}
	if !catalog["users_info"].Shared {
		t.Fatal("users_info must remain verification-only shared data")
	}
	for _, table := range []string{"request_asset", "mga_outcome_criteria_asset", "mga_outcome_criteria_threat"} {
		if !knownKeylessAssetScope(catalog[table]) {
			t.Fatalf("missing keyless ownership adapter for %s", table)
		}
	}
}
