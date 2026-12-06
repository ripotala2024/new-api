package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestRejectCredentialInInput(t *testing.T) {
	var out bytes.Buffer
	err := run(strings.NewReader(`{"token":"fixture-secret"}`), &out, "")
	if err == nil || strings.Contains(err.Error(), "fixture-secret") || out.Len() != 0 {
		t.Fatal("must reject extra field without disclosing it")
	}
}
