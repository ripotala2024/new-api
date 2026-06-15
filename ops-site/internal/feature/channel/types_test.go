package channel

import "testing"

func TestStatusLabel(t *testing.T) {
	cases := map[int]string{1: "enabled", 2: "manually_disabled", 3: "auto_disabled", 0: "unknown"}
	for raw, want := range cases {
		if got := statusLabel(raw); got != want {
			t.Errorf("statusLabel(%d) = %q, want %q", raw, got, want)
		}
	}
}
