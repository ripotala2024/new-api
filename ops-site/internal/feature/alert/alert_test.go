package alert

import (
	"strings"
	"testing"
)

func TestBalanceMarkdown(t *testing.T) {
	md := BalanceMarkdown("站A", 45.5, 100)
	if !strings.Contains(md, "站A") || !strings.Contains(md, "45.5") || !strings.Contains(md, "100") {
		t.Errorf("balance md missing fields: %q", md)
	}
	if !strings.Contains(md, "余额") {
		t.Errorf("balance md missing title: %q", md)
	}
}

func TestDegradeMarkdown(t *testing.T) {
	md := DegradeMarkdown("R1", 7, "disable", 5)
	if !strings.Contains(md, "R1") || !strings.Contains(md, "7") || !strings.Contains(md, "5") {
		t.Errorf("degrade md missing fields: %q", md)
	}
	if !strings.Contains(md, "禁用") {
		t.Errorf("degrade md missing action text: %q", md)
	}
}
