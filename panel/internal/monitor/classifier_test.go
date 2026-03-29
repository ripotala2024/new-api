package monitor

import (
	"testing"
)

func TestClassifyLevel1_AutoBan(t *testing.T) {
	c := NewClassifier(nil)

	tests := []struct {
		name       string
		errorCode  string
		errorType  string
		statusCode int
		message    string
	}{
		{"invalid_api_key", "invalid_api_key", "", 0, ""},
		{"billing_not_active", "billing_not_active", "", 0, ""},
		{"Arrearage", "Arrearage", "", 0, ""},
		{"account_deactivated", "account_deactivated", "", 0, ""},
		{"insufficient_quota", "", "insufficient_quota", 0, ""},
		{"authentication_error", "", "authentication_error", 0, ""},
		{"credit_balance_keyword", "", "", 0, "Your credit balance is too low"},
		{"504_no_retry", "", "", 504, ""},
		{"524_no_retry", "", "", 524, ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			info := &ErrorInfo{
				ErrorCode:  tt.errorCode,
				ErrorType:  tt.errorType,
				StatusCode: tt.statusCode,
				Message:    tt.message,
			}
			level := c.Classify(info)
			if level != 1 {
				t.Errorf("expected level 1, got %d", level)
			}
		})
	}
}

func TestClassifyLevel2_Retryable5xx(t *testing.T) {
	c := NewClassifier(nil)

	codes := []int{500, 501, 502, 503, 505, 520, 523, 525, 599}
	for _, code := range codes {
		info := &ErrorInfo{StatusCode: code}
		level := c.Classify(info)
		if level != 2 {
			t.Errorf("status %d: expected level 2, got %d", code, level)
		}
	}

	errorCodes := []string{"do_request_failed", "empty_response", "bad_response", "channel:response_time_exceeded"}
	for _, ec := range errorCodes {
		info := &ErrorInfo{ErrorCode: ec}
		level := c.Classify(info)
		if level != 2 {
			t.Errorf("error_code %s: expected level 2, got %d", ec, level)
		}
	}
}

func TestClassifyLevel3_UserSide(t *testing.T) {
	c := NewClassifier(nil)

	errorCodes := []string{"invalid_request", "sensitive_words_detected", "prompt_blocked", "insufficient_user_quota"}
	for _, ec := range errorCodes {
		info := &ErrorInfo{ErrorCode: ec}
		level := c.Classify(info)
		if level != 3 {
			t.Errorf("error_code %s: expected level 3, got %d", ec, level)
		}
	}
}
