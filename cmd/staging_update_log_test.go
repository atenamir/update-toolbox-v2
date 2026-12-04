package cmd

import (
	"bytes"
	"testing"
)

func TestUpdateLogRedirectIsPlain(t *testing.T) {
	var b bytes.Buffer
	printUpdateLog(&b, "[ERROR] Update process failed")
	if b.String() != "[ERROR] Update process failed\n" {
		t.Fatalf("redirected log changed: %q", b.String())
	}
}
