package controller

import (
	"errors"
	"strings"
)

// validateReadOnlySQL 校验 SQL 为单条只读 SELECT/WITH 查询。
// 护栏：非空、单语句（去尾分号后不得再含分号）、必须 SELECT 或 WITH 起始、
// 不得含写/DDL 关键字。
func validateReadOnlySQL(sql string) error {
	s := strings.TrimSpace(sql)
	if s == "" {
		return errors.New("SQL 为空")
	}
	// 去掉结尾单个分号；其余位置出现分号视为多语句。
	s = strings.TrimSuffix(s, ";")
	if strings.Contains(s, ";") {
		return errors.New("禁止多语句")
	}
	upper := strings.ToUpper(s)
	if !(strings.HasPrefix(upper, "SELECT") || strings.HasPrefix(upper, "WITH")) {
		return errors.New("只允许 SELECT / WITH 查询")
	}
	// 写/DDL 关键字黑名单（词边界匹配，避免误伤列名如 selected）。
	forbidden := []string{
		"INSERT", "UPDATE", "DELETE", "DROP", "ALTER", "CREATE",
		"TRUNCATE", "REPLACE", "GRANT", "REVOKE", "MERGE", "CALL",
		"ATTACH", "PRAGMA", "VACUUM",
	}
	for _, kw := range forbidden {
		if containsWord(upper, kw) {
			return errors.New("禁止写/DDL 关键字: " + kw)
		}
	}
	return nil
}

// containsWord 判断 upper 中是否含独立单词 word（前后为非字母数字下划线）。
func containsWord(upper, word string) bool {
	idx := 0
	for {
		i := strings.Index(upper[idx:], word)
		if i < 0 {
			return false
		}
		start := idx + i
		end := start + len(word)
		leftOK := start == 0 || !isWordChar(upper[start-1])
		rightOK := end == len(upper) || !isWordChar(upper[end])
		if leftOK && rightOK {
			return true
		}
		idx = end
	}
}

func isWordChar(b byte) bool {
	return b == '_' ||
		(b >= 'A' && b <= 'Z') ||
		(b >= 'a' && b <= 'z') ||
		(b >= '0' && b <= '9')
}
