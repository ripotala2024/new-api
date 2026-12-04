package mirror

import (
	"bytes"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
)

type CCHFake200Diagnostics struct {
	Detected       bool
	Code           string
	StatusInferred bool
	Evidence       string
	Fallback       bool
	Terminal       bool
}

func ClassifyCCHFake200(errorMessage, providerChainJSON string, finalStatus *int) (CCHFake200Diagnostics, []CCHProviderAttemptFact, error) {
	entries, err := decodeCCHProviderChain(providerChainJSON)
	if err != nil {
		return CCHFake200Diagnostics{}, nil, err
	}

	explicit := false
	inferred := false
	code := extractCCHFake200Code(errorMessage)
	if code != "" {
		explicit = true
	}

	attempts := make([]CCHProviderAttemptFact, 0, len(entries))
	for index, entry := range entries {
		attemptCode := ""
		for _, key := range []string{"errorMessage", "error_message", "message", "error", "code"} {
			if value := stringValue(entry[key]); value != "" {
				if found := extractCCHFake200Code(value); found != "" && attemptCode == "" {
					attemptCode = found
				}
			}
		}
		statusInferred := boolValue(entry["statusCodeInferred"]) || boolValue(entry["status_code_inferred"])
		if statusInferred {
			inferred = true
		}
		if attemptCode != "" {
			explicit = true
			if code == "" {
				code = attemptCode
			}
		}
		status := intPointer(entry["statusCode"])
		if status == nil {
			status = intPointer(entry["status_code"])
		}
		attempts = append(attempts, CCHProviderAttemptFact{
			AttemptIndex:       index,
			UpstreamRequestID:  firstString(entry, "upstreamRequestId", "upstream_request_id", "providerRequestId", "provider_request_id"),
			StatusCode:         status,
			StatusCodeInferred: statusInferred,
			Fake200Detected:    attemptCode != "" || statusInferred,
			Fake200Code:        attemptCode,
			ErrorMessage:       firstString(entry, "errorMessage", "error_message", "message"),
			RetryReason:        firstString(entry, "reason", "retryReason", "retry_reason"),
			IsFinalAttempt:     index == len(entries)-1,
		})
	}

	detected := explicit || inferred
	evidence := ""
	switch {
	case explicit:
		evidence = "explicit_fake200_marker"
	case inferred:
		evidence = "status_inferred_only"
	}

	result := CCHFake200Diagnostics{
		Detected:       detected,
		Code:           code,
		StatusInferred: inferred,
		Evidence:       evidence,
	}
	if detected && finalStatus != nil {
		result.Fallback = *finalStatus >= 200 && *finalStatus <= 299
		result.Terminal = !result.Fallback
	}
	return result, attempts, nil
}

func decodeCCHProviderChain(raw string) ([]map[string]any, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, nil
	}
	var entries []map[string]any
	if err := decodeJSONUseNumber([]byte(raw), &entries); err == nil {
		return entries, nil
	}
	var envelope map[string]any
	if err := decodeJSONUseNumber([]byte(raw), &envelope); err != nil {
		return nil, errors.New("invalid CCH provider_chain JSON")
	}
	for _, key := range []string{"attempts", "provider_chain", "providerChain"} {
		if value, ok := envelope[key]; ok {
			bytes, err := json.Marshal(value)
			if err != nil {
				return nil, errors.New("invalid CCH provider_chain envelope")
			}
			if err := decodeJSONUseNumber(bytes, &entries); err != nil {
				return nil, errors.New("invalid CCH provider_chain attempts")
			}
			return entries, nil
		}
	}
	return nil, errors.New("CCH provider_chain is neither an array nor an attempts envelope")
}

func decodeJSONUseNumber(raw []byte, target any) error {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	return decoder.Decode(target)
}

func extractCCHFake200Code(value string) string {
	const prefix = "FAKE_200_"
	start := strings.Index(value, prefix)
	if start < 0 {
		return ""
	}
	end := start + len(prefix)
	for end < len(value) {
		ch := value[end]
		if (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9') || ch == '_' {
			end++
			continue
		}
		break
	}
	if end == start+len(prefix) {
		return ""
	}
	return value[start:end]
}

func stringValue(value any) string {
	switch typed := value.(type) {
	case string:
		return strings.TrimSpace(typed)
	case []byte:
		return strings.TrimSpace(string(typed))
	case json.Number:
		return strings.TrimSpace(typed.String())
	case float64:
		// PostgreSQL JSONB decoded through encoding/json represents integer
		// request IDs as float64. Format with 'f' so IDs never become
		// scientific notation before they are used for an exact join.
		return strings.TrimSpace(strconv.FormatFloat(typed, 'f', -1, 64))
	case float32:
		return strings.TrimSpace(strconv.FormatFloat(float64(typed), 'f', -1, 32))
	case int:
		return strconv.Itoa(typed)
	case int64:
		return strconv.FormatInt(typed, 10)
	case int32:
		return strconv.FormatInt(int64(typed), 10)
	default:
		return ""
	}
}

func firstString(values map[string]any, keys ...string) string {
	for _, key := range keys {
		if value := stringValue(values[key]); value != "" {
			return value
		}
	}
	return ""
}

func boolValue(value any) bool {
	switch typed := value.(type) {
	case bool:
		return typed
	case string:
		result, _ := strconv.ParseBool(strings.TrimSpace(typed))
		return result
	case float64:
		return typed != 0
	case int:
		return typed != 0
	default:
		return false
	}
}

func intPointer(value any) *int {
	switch typed := value.(type) {
	case float64:
		result := int(typed)
		return &result
	case int:
		result := typed
		return &result
	case int64:
		result := int(typed)
		return &result
	case json.Number:
		result, err := strconv.ParseInt(typed.String(), 10, 0)
		if err == nil {
			value := int(result)
			return &value
		}
	case string:
		result, err := strconv.Atoi(strings.TrimSpace(typed))
		if err == nil {
			return &result
		}
	}
	return nil
}
