package mirror

import "testing"

func TestDecodeCCHRequestRowBuildsFactsAndAttempts(t *testing.T) {
	row, attempts, err := decodeCCHRequestRow([]byte(`{
		"id": 41,
		"created_at": 1764700000,
		"updated_at": 1764700002,
		"cch_request_id": "cch-41",
		"upstream_request_id": "provider-41",
		"status_code": 200,
		"error_message": "",
		"provider_chain": [
			{"statusCode": 502, "statusCodeInferred": false, "errorMessage": "FAKE_200_JSON_ERROR_MESSAGE_NON_EMPTY"},
			{"statusCode": 200, "statusCodeInferred": false, "errorMessage": ""}
		],
		"cost_usd": 0
	}`), "cn-main")
	if err != nil {
		t.Fatal(err)
	}
	if row.SourceSite != "cn-main" || row.CCHRequestID != "cch-41" || row.UpstreamRequestID != "provider-41" {
		t.Fatalf("unexpected identity: %+v", row)
	}
	if !row.Fake200Detected || !row.FallbackSucceeded || row.TerminalFailure {
		t.Fatalf("unexpected fake-200 outcome: %+v", row)
	}
	if len(attempts) != 2 || attempts[0].AttemptIndex != 0 || !attempts[1].IsFinalAttempt {
		t.Fatalf("unexpected attempts: %+v", attempts)
	}
}

func TestDecodeCCHRequestRowUsesStableFallbackIdentity(t *testing.T) {
	row, _, err := decodeCCHRequestRow([]byte(`{
		"id": 99,
		"created_at": 1764700000,
		"status_code": 502,
		"error_message": "FAKE_200_JSON_ERROR_MESSAGE_NON_EMPTY",
		"provider_chain": null,
		"cost_usd": 0
	}`), "intl-main")
	if err != nil {
		t.Fatal(err)
	}
	if row.CCHRequestID != "cch-row:99" || !row.Fake200Detected || !row.TerminalFailure {
		t.Fatalf("unexpected fallback row: %+v", row)
	}
}

func TestDecodeCCHUsageRow(t *testing.T) {
	row, err := decodeCCHUsageRow([]byte(`{
		"id": 7,
		"request_id": 123456789,
		"cch_request_id": "cch-7",
		"status_code": 200,
		"is_success": true,
		"input_tokens": 10,
		"output_tokens": 4,
		"cache_read_input_tokens": 2,
		"cache_creation_input_tokens": 3,
		"cost_usd": 0.12,
		"created_at": 1764700000,
		"updated_at": 1764700012
	}`), "cn-main")
	if err != nil {
		t.Fatal(err)
	}
	if row.UsageLedgerID != 7 || row.RequestID != "123456789" || row.CCHRequestID != "cch-7" || row.PromptTokens != 10 ||
		row.CompletionTokens != 4 || row.CacheReadTokens != 2 || row.CacheCreationTokens != 3 || row.UpdatedAt != 1764700012 {
		t.Fatalf("unexpected usage row: %+v", row)
	}
}

func TestStringValueKeepsNumericIDDecimal(t *testing.T) {
	if got := stringValue(float64(900719925)); got != "900719925" {
		t.Fatalf("numeric request ID=%q", got)
	}
}
\nfunc TestDecodeCCHUsageRowKeepsLargeNumericRequestID(t *testing.T) {\n\trow, err := decodeCCHUsageRow([]byte(`{\n\t\t"id": 7,\n\t\t"request_id": 9007199254740993,\n\t\t"cch_request_id": "cch-large",\n\t\t"status_code": 200,\n\t\t"is_success": true,\n\t\t"input_tokens": 10,\n\t\t"output_tokens": 4,\n\t\t"cache_read_input_tokens": 2,\n\t\t"cache_creation_input_tokens": 3,\n\t\t"cost_usd": 0.12,\n\t\t"created_at": 1764700000,\n\t\t"updated_at": 1764700012\n\t}`), "cn-main")\n\tif err != nil {\n\t\tt.Fatal(err)\n\t}\n\tif row.RequestID != "9007199254740993" {\n\t\tt.Fatalf("large numeric request ID=%q", row.RequestID)\n\t}\n}\n