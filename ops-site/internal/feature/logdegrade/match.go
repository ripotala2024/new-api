package logdegrade

import (
	"regexp"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/ops-site/internal/shell/upstream"
)

type codeRange struct{ start, end int }

// parseStatusCodes 解析 "429,500-502" → []codeRange；空串=空集（=不限）。
func parseStatusCodes(s string) []codeRange {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	var out []codeRange
	for _, tok := range strings.Split(s, ",") {
		tok = strings.TrimSpace(tok)
		if tok == "" {
			continue
		}
		if i := strings.Index(tok, "-"); i > 0 {
			a, _ := strconv.Atoi(strings.TrimSpace(tok[:i]))
			b, _ := strconv.Atoi(strings.TrimSpace(tok[i+1:]))
			if a > 0 && b >= a {
				out = append(out, codeRange{a, b})
			}
		} else if a, err := strconv.Atoi(tok); err == nil {
			out = append(out, codeRange{a, a})
		}
	}
	return out
}

// matchStatusCode 空集=不限(恒 true)；否则 code 落任一范围即 true。
func matchStatusCode(set []codeRange, code int) bool {
	if len(set) == 0 {
		return true
	}
	for _, r := range set {
		if code >= r.start && code <= r.end {
			return true
		}
	}
	return false
}

// compileRegex 编译 content 正则；空串返回 nil(不限)；编译失败返回 error。
func compileRegex(expr string) (*regexp.Regexp, error) {
	if strings.TrimSpace(expr) == "" {
		return nil, nil
	}
	return regexp.Compile(expr)
}

// matchContent nil 正则=不限(恒 true)；否则 MatchString。
func matchContent(re *regexp.Regexp, content string) bool {
	if re == nil {
		return true
	}
	return re.MatchString(content)
}

// matchErrorCodes 累计错误码分布中命中 set 的 count 之和。set 为空=不限，返回全部 count 之和。
// codes 的 Code 为字符串（如 "429"），非数字项按 0 处理（不落任何范围，除非 set 为空）。
func matchErrorCodes(set []codeRange, codes []upstream.LogStatErrCode) int64 {
	if len(set) == 0 {
		// 不限条件，返回全部 count 之和
		var total int64
		for _, ec := range codes {
			total += ec.Count
		}
		return total
	}
	// set 非空，累计匹配的 count
	var sum int64
	for _, ec := range codes {
		code, _ := strconv.Atoi(ec.Code)
		if matchStatusCode(set, code) {
			sum += ec.Count
		}
	}
	return sum
}

