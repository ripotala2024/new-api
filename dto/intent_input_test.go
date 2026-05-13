package dto

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestPickFirstAndLast(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		in   []string
		want []string
	}{
		{"empty", nil, nil},
		{"single", []string{"a"}, []string{"a"}},
		{"first-eq-last-dedup", []string{"a", "a"}, []string{"a"}},
		{"two-distinct", []string{"a", "b"}, []string{"a", "b"}},
		{"multiple-keeps-first-and-last", []string{"a", "b", "c"}, []string{"a", "c"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.want, pickFirstAndLast(tc.in))
		})
	}
}
