package balance

import "testing"

func TestStateOf_BoundaryMatchesLegacy(t *testing.T) {
	cases := []struct {
		balance, threshold float64
		want               string
	}{
		{150, 100, "ok"},
		{100, 100, "ok"},
		{99.99, 100, "below"},
		{0, 100, "below"},
		{50, 0, "ok"},
	}
	for _, c := range cases {
		if got := StateOf(c.balance, c.threshold); got != c.want {
			t.Errorf("StateOf(%v,%v)=%q want %q", c.balance, c.threshold, got, c.want)
		}
	}
}

func TestShouldAlert_StateTransition(t *testing.T) {
	cases := []struct {
		name      string
		prev, cur string
		want      bool
	}{
		{"首次跌破(ok->below)", "ok", "below", true},
		{"持续不足(below->below)不重复", "below", "below", false},
		{"恢复(below->ok)不告警", "below", "ok", false},
		{"持续正常(ok->ok)", "ok", "ok", false},
		{"无上次记录(空->below)不告警", "", "below", false},
		{"无上次记录(空->ok)", "", "ok", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := ShouldAlert(c.prev, c.cur); got != c.want {
				t.Errorf("ShouldAlert(%q,%q)=%v want %v", c.prev, c.cur, got, c.want)
			}
		})
	}
}

func TestDedupKey_MatchesLegacy(t *testing.T) {
	if got := DedupKey(42); got != "balance:42:insufficient" {
		t.Errorf("DedupKey(42)=%q want balance:42:insufficient", got)
	}
}
