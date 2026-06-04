package erroraggr

import (
	"encoding/json"
	"regexp"
)

type ErrorParser struct {
	patterns map[string]*regexp.Regexp
}

func NewErrorParser() *ErrorParser {
	return &ErrorParser{
		patterns: map[string]*regexp.Regexp{
			"timeout":            regexp.MustCompile(`(?i)timeout|timed out|504`),
			"rate_limit":         regexp.MustCompile(`(?i)rate.?limit|too many requests`),
			"invalid_api_key":    regexp.MustCompile(`(?i)invalid.?api.?key|unauthorized|401`),
			"insufficient_quota": regexp.MustCompile(`(?i)insufficient.?quota|quota exceeded`),
			"model_not_found":    regexp.MustCompile(`(?i)model.*not\s+found|404`),
			"bad_request":        regexp.MustCompile(`(?i)bad.?request|400`),
			"server_error":       regexp.MustCompile(`(?i)500|internal.?server`),
		},
	}
}

// ParseErrorCode 三层降级提取错误码
func (p *ErrorParser) ParseErrorCode(content string, otherJSON string) string {
	// 第一层：从 other JSON 提取
	if code := p.extractFromJSON(otherJSON); code != "" {
		return code
	}

	// 第二层：正则匹配 content
	if code := p.extractFromContent(content); code != "" {
		return code
	}

	// 第三层：兜底
	return "unknown"
}

func (p *ErrorParser) extractFromJSON(otherJSON string) string {
	if otherJSON == "" {
		return ""
	}
	var data map[string]interface{}
	if err := json.Unmarshal([]byte(otherJSON), &data); err != nil {
		return ""
	}
	if code, ok := data["error_code"].(string); ok {
		return code
	}
	return ""
}

func (p *ErrorParser) extractFromContent(content string) string {
	for code, pattern := range p.patterns {
		if pattern.MatchString(content) {
			return code
		}
	}
	return ""
}
