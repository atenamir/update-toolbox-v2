package organization

import "testing"

func TestV1CatalogAndTenantValidation(t *testing.T) {
	if len(Catalog()) != 111 {
		t.Fatalf("unexpected V1 coverage %d", len(Catalog()))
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
