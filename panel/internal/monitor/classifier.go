package monitor

import (
	"strings"

	"github.com/jmoiron/sqlx"
)

type ErrorInfo struct {
	ErrorCode  string `json:"error_code"`
	ErrorType  string `json:"error_type"`
	StatusCode int    `json:"status_code"`
	ChannelID  int    `json:"channel_id"`
	Message    string `json:"message"`
}

type Classifier struct {
	db *sqlx.DB
}

func NewClassifier(db *sqlx.DB) *Classifier {
	return &Classifier{db: db}
}

var level1ErrorCodes = map[string]bool{
	"invalid_api_key":                true,
	"account_deactivated":            true,
	"billing_not_active":             true,
	"Arrearage":                      true,
	"pre_consume_token_quota_failed": true,
}

var level1ErrorTypes = map[string]bool{
	"insufficient_quota":   true,
	"authentication_error": true,
	"permission_error":     true,
	"forbidden":            true,
}

var level1Keywords = []string{
	"credit balance is too low",
	"organization has been disabled",
	"exceeded your current quota",
	"not authorized",
	"security token included in the request is invalid",
	"operation not allowed",
}

var level1StatusCodes = map[int]bool{
	504: true,
	524: true,
}

var level2ErrorCodes = map[string]bool{
	"do_request_failed":              true,
	"empty_response":                 true,
	"bad_response":                   true,
	"bad_response_body":              true,
	"bad_response_status_code":       true,
	"read_response_body_failed":      true,
	"channel:response_time_exceeded": true,
	"aws_invoke_error":               true,
}

var level3ErrorCodes = map[string]bool{
	"invalid_request":          true,
	"sensitive_words_detected": true,
	"prompt_blocked":           true,
	"convert_request_failed":   true,
	"bad_request_body":         true,
	"read_request_body_failed": true,
	"insufficient_user_quota":  true,
	"model_not_found":          true,
}

func (c *Classifier) Classify(info *ErrorInfo) int {
	if c.db != nil {
		if level := c.checkCustomRules(info); level > 0 {
			return level
		}
	}

	if level1ErrorCodes[info.ErrorCode] {
		return 1
	}
	if level1ErrorTypes[info.ErrorType] {
		return 1
	}
	if level1StatusCodes[info.StatusCode] {
		return 1
	}
	lowerMsg := strings.ToLower(info.Message)
	for _, kw := range level1Keywords {
		if strings.Contains(lowerMsg, kw) {
			return 1
		}
	}

	if level2ErrorCodes[info.ErrorCode] {
		return 2
	}
	if isRetryable5xx(info.StatusCode) {
		return 2
	}

	if level3ErrorCodes[info.ErrorCode] {
		return 3
	}

	return 3
}

func isRetryable5xx(code int) bool {
	if code < 500 || code > 599 {
		return false
	}
	if code == 504 || code == 524 {
		return false
	}
	return true
}

func (c *Classifier) checkCustomRules(info *ErrorInfo) int {
	var rules []struct {
		Level int `db:"level"`
	}

	if info.ErrorCode != "" {
		c.db.Select(&rules,
			"SELECT level FROM alert_rules WHERE error_code = ? AND enabled = 1 LIMIT 1",
			info.ErrorCode)
		if len(rules) > 0 {
			return rules[0].Level
		}
	}

	if info.StatusCode > 0 {
		c.db.Select(&rules,
			"SELECT level FROM alert_rules WHERE status_code = ? AND enabled = 1 LIMIT 1",
			info.StatusCode)
		if len(rules) > 0 {
			return rules[0].Level
		}
	}

	return 0
}
