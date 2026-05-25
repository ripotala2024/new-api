package sqltpl

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
)

var (
	reBlockComment = regexp.MustCompile(`/\*[\s\S]*?\*/`)
	reLineComment  = regexp.MustCompile(`(?m)--[^\n]*`)
	blacklistRe    = regexp.MustCompile(`(?i)\b(DROP|TRUNCATE|ALTER|CREATE|RENAME|GRANT|REVOKE|ATTACH|DETACH|LOAD_FILE|OUTFILE|DUMPFILE|COPY|PG_READ_FILE|PG_LS_DIR|LO_IMPORT|LO_EXPORT)\b`)
	firstKwRe      = regexp.MustCompile(`(?i)^\s*([A-Z]+)`)
)

// Validate 对模板 SQL 做静态安全校验。
func Validate(sqlText string, op DbOp) error {
	if strings.TrimSpace(sqlText) == "" {
		return errors.New("sql_text is empty")
	}

	stripped := stripStringLiterals(sqlText)
	if reBlockComment.MatchString(stripped) {
		return errors.New("block comments (/* */) are not allowed in templates")
	}
	if reLineComment.MatchString(stripped) {
		return errors.New("line comments (--) are not allowed in templates")
	}

	if m := blacklistRe.FindString(stripped); m != "" {
		return fmt.Errorf("forbidden keyword: %s", strings.ToUpper(m))
	}

	match := firstKwRe.FindStringSubmatch(stripped)
	if len(match) < 2 {
		return errors.New("sql_text has no leading keyword")
	}
	first := strings.ToUpper(match[1])

	switch op {
	case DbOpQuery:
		if first != "SELECT" && first != "WITH" {
			return fmt.Errorf("query template must start with SELECT or WITH, got %s", first)
		}
	case DbOpExec:
		if first != "INSERT" && first != "UPDATE" && first != "DELETE" {
			return fmt.Errorf("exec template must start with INSERT/UPDATE/DELETE, got %s", first)
		}
	default:
		return fmt.Errorf("unknown db_op: %s", op)
	}

	body := strings.TrimRight(strings.TrimSpace(stripped), ";")
	if strings.Contains(body, ";") {
		return errors.New("multiple statements are not allowed")
	}

	return nil
}

// stripStringLiterals 将字符串字面量内容移除，但保留引号位置，避免误伤注释与黑名单扫描。
func stripStringLiterals(s string) string {
	var b strings.Builder
	inSingle := false
	inDouble := false

	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case inSingle:
			if c == '\'' {
				if i+1 < len(s) && s[i+1] == '\'' {
					i++
					continue
				}
				inSingle = false
				b.WriteByte('\'')
				b.WriteByte('\'')
			}
		case inDouble:
			if c == '"' {
				inDouble = false
				b.WriteByte('"')
				b.WriteByte('"')
			}
		default:
			switch c {
			case '\'':
				inSingle = true
				b.WriteByte('\'')
				b.WriteByte('\'')
			case '"':
				inDouble = true
				b.WriteByte('"')
				b.WriteByte('"')
			default:
				b.WriteByte(c)
			}
		}
	}

	return b.String()
}
