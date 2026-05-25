package sqltpl

import "testing"

func TestValidate_QueryAcceptsSelect(t *testing.T) {
	if err := Validate("SELECT * FROM users WHERE id = @id", DbOpQuery); err != nil {
		t.Fatalf("expected nil, got %v", err)
	}
}

func TestValidate_QueryAcceptsWith(t *testing.T) {
	if err := Validate("WITH t AS (SELECT 1) SELECT * FROM t", DbOpQuery); err != nil {
		t.Fatalf("expected nil, got %v", err)
	}
}

func TestValidate_QueryRejectsInsert(t *testing.T) {
	if err := Validate("INSERT INTO users VALUES (1)", DbOpQuery); err == nil {
		t.Fatal("query 模板不应接受 INSERT")
	}
}

func TestValidate_ExecAcceptsInsertUpdateDelete(t *testing.T) {
	cases := []string{
		"INSERT INTO logs VALUES (1)",
		"UPDATE users SET name = @n WHERE id = @id",
		"DELETE FROM logs WHERE id < @id",
	}
	for _, sql := range cases {
		if err := Validate(sql, DbOpExec); err != nil {
			t.Fatalf("exec 模板应接受 %q: %v", sql, err)
		}
	}
}

func TestValidate_ExecRejectsSelect(t *testing.T) {
	if err := Validate("SELECT * FROM users", DbOpExec); err == nil {
		t.Fatal("exec 模板不应接受 SELECT")
	}
}

func TestValidate_RejectsBlacklist(t *testing.T) {
	black := []string{
		"DROP TABLE users",
		"TRUNCATE TABLE logs",
		"ALTER TABLE x ADD COLUMN y INT",
		"CREATE TABLE x (id INT)",
		"GRANT ALL ON x TO y",
		"REVOKE ALL ON x FROM y",
		"ATTACH DATABASE 'x' AS x",
		"DETACH DATABASE x",
		"SELECT load_file('/etc/passwd')",
		"SELECT * INTO OUTFILE '/tmp/x' FROM users",
		"SELECT pg_read_file('/etc/passwd')",
		"COPY users TO '/tmp/x'",
	}
	for _, s := range black {
		// 多数关键字本身已让首关键字校验失败，但即使首关键字过了也要拦
		if err := Validate(s, DbOpQuery); err == nil {
			if err2 := Validate(s, DbOpExec); err2 == nil {
				t.Fatalf("应拒绝 %q", s)
			}
		}
	}
}

func TestValidate_RejectsMultiStatement(t *testing.T) {
	if err := Validate("SELECT 1; DELETE FROM users", DbOpQuery); err == nil {
		t.Fatal("应拒绝多语句")
	}
}

func TestValidate_AcceptsTrailingSemicolon(t *testing.T) {
	if err := Validate("SELECT 1;", DbOpQuery); err != nil {
		t.Fatalf("末尾分号应被接受: %v", err)
	}
}

func TestValidate_RejectsLineComment(t *testing.T) {
	if err := Validate("SELECT 1 -- DROP TABLE x", DbOpQuery); err == nil {
		t.Fatal("应拒绝行注释")
	}
}

func TestValidate_RejectsBlockComment(t *testing.T) {
	if err := Validate("SELECT /* x */ 1", DbOpQuery); err == nil {
		t.Fatal("应拒绝块注释")
	}
}

func TestValidate_KeywordInsideStringLiteralAllowed(t *testing.T) {
	// 'DROP' 在字符串字面量里不应触发黑名单
	if err := Validate("SELECT 'DROP TABLE' AS msg", DbOpQuery); err != nil {
		t.Fatalf("字符串字面量内关键字不应触发黑名单: %v", err)
	}
}

func TestValidate_KeywordAsColumnNameAllowed(t *testing.T) {
	// 列名 dropped_at 不应被 DROP 关键字误伤
	if err := Validate("SELECT dropped_at FROM users", DbOpQuery); err != nil {
		t.Fatalf("列名包含 'drop' 子串不应触发黑名单: %v", err)
	}
}
