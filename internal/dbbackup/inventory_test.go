package dbbackup

import (
	"strings"
	"testing"
)

func TestInventoryRejectsUnexpectedObjectsAndMissingAfterRestore(t *testing.T) {
	source, err := parseInventory([]byte("TABLE:BASE TABLE:61\nROUTINE:PROCEDURE:62\n"))
	if err != nil {
		t.Fatal(err)
	}
	missing, err := parseInventory([]byte("TABLE:BASE TABLE:61\n"))
	if err != nil {
		t.Fatal(err)
	}
	if err := source.CheckNoUnexpectedObjects(missing); err != nil {
		t.Fatal(err)
	}
	if source.CheckEqual(missing) == nil {
		t.Fatal("missing source object accepted after restore")
	}
	extra, err := parseInventory([]byte("TABLE:BASE TABLE:61\nROUTINE:PROCEDURE:62\nEVENT:63\n"))
	if err != nil {
		t.Fatal(err)
	}
	if err := source.CheckNoUnexpectedObjects(extra); err == nil || !strings.Contains(err.Error(), "unexpected database objects") {
		t.Fatalf("unexpected object accepted: %v", err)
	}
	if err := source.CheckEqual(source); err != nil {
		t.Fatal(err)
	}
}

func TestInventoryRejectsMalformedOutput(t *testing.T) {
	for _, input := range []string{"TABLE:BASE TABLE:61", "TABLE:BASE TABLE:zz\n", "TABLE:BASE TABLE:61\nTABLE:BASE TABLE:61\n", "INVALID:61\n", "EVENT:\n"} {
		if _, err := parseInventory([]byte(input)); err == nil {
			t.Errorf("accepted malformed inventory %q", input)
		}
	}
}
