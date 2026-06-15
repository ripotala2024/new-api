package token

import "testing"

func TestMaskToken(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want string
	}{
		{"empty", "", "****"},
		{"too_short_8", "12345678", "****"},
		{"normal", "sk-abcd1234efgh5678", "sk-a***5678"},
		{"exact_9", "123456789", "1234***6789"},
		{"long_with_dashes", "sk-proj-AbCdEfGhIjKl", "sk-p***IjKl"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := MaskToken(c.raw); got != c.want {
				t.Errorf("MaskToken(%q) = %q, want %q", c.raw, got, c.want)
			}
		})
	}
}
