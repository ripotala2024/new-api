package urlvalidator

import "testing"

func TestValidate(t *testing.T) {
	cases := []struct {
		name    string
		input   string
		wantErr bool
	}{
		{"happy https", "https://example.com/path", false},
		{"happy http", "http://example.com", false},
		{"empty", "", true},
		{"no scheme", "example.com/path", true},
		{"ftp scheme", "ftp://example.com", true},
		{"javascript scheme", "javascript:alert(1)", true},
		{"empty host", "https:///path", true},
		{"idn host", "https://例子.测试", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := Validate(tc.input)
			if (err != nil) != tc.wantErr {
				t.Fatalf("Validate(%q) err=%v, wantErr=%v", tc.input, err, tc.wantErr)
			}
		})
	}
}
