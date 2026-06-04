package erroraggr

import (
	"encoding/json"
	"regexp"
)

// patternEntry 错误码模式条目，按优先级排序
type patternEntry struct {
	code    string
	pattern *regexp.Regexp
}

type ErrorParser struct {
	patterns []patternEntry
}

// NewErrorParser 模式按特异性优先级排序：更具体的模式（4xx/5xx 状态码、特定关键词）先于通用模式
func NewErrorParser() *ErrorParser {
	return &ErrorParser{
		patterns: []patternEntry{
			{"invalid_api_key", regexp.MustCompile(`(?i)invalid.?api.?key|unauthorized|\b401\b`)},
			{"insufficient_quota", regexp.MustCompile(`(?i)insufficient.?quota|quota exceeded`)},
			{"rate_limit", regexp.MustCompile(`(?i)rate.?limit|too many requests|\b429\b`)},
			{"model_not_found", regexp.MustCompile(`(?i)model.*not\s+found|\b404\b`)},
			{"timeout", regexp.MustCompile(`(?i)timeout|timed out|\b504\b`)},
			{"bad_request", regexp.MustCompile(`(?i)bad.?request|\b400\b`)},
			{"server_error", regexp.MustCompile(`(?i)internal.?server|\b500\b|\b502\b|\b503\b`)},
		},
	}
}

// ParseErrorCode 三层降级提取错误码
func (p *ErrorParser) ParseErrorCode(content string, otherJSON string) string {
	if code := p.extractFromJSON(otherJSON); code != "" {
		return code
	}
	if code := p.extractFromContent(content); code != "" {
		return code
	}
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
	for _, entry := range p.patterns {
		if entry.pattern.MatchString(content) {
			return entry.code
		}
	}
	return ""
}
