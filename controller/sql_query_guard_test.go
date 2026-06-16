package controller

import "testing"

func TestValidateReadOnlySQL(t *testing.T) {
	ok := []string{
		"SELECT * FROM users",
		"  select id from logs where id > 1 ",
		"WITH t AS (SELECT 1) SELECT * FROM t",
	}
	for _, q := range ok {
		if err := validateReadOnlySQL(q); err != nil {
			t.Errorf("应放行: %q, err=%v", q, err)
		}
	}
	bad := map[string]string{
		"INSERT INTO users VALUES(1)": "写语句",
		"UPDATE users SET a=1":        "写语句",
		"DELETE FROM users":           "写语句",
		"DROP TABLE users":            "DDL",
		"SELECT 1; DELETE FROM users": "多语句",
		"SELECT 1; SELECT 2":          "多语句",
		"":                            "空",
		"   ":                         "空",
		"TRUNCATE users":              "写语句",
		"ALTER TABLE users ADD c INT": "DDL",
	}
	for q, why := range bad {
		if err := validateReadOnlySQL(q); err == nil {
			t.Errorf("应拒绝(%s): %q", why, q)
		}
	}
}
