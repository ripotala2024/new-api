package mirror

// CCHRequestFact is the row-level analytical fact for one CC Hub request.
// It deliberately keeps the customer-facing request and CCH's provider
// attempts separate: one New API request may produce several attempts.
type CCHRequestFact struct {
	SourceRowID           int64  `json:"source_row_id"`
	SourceSite            string `json:"source_site_id"`
	CCHRequestID          string `json:"cch_request_id"`
	SourceRequestID       string `json:"source_request_id,omitempty"`
	UpstreamRequestID     string `json:"upstream_request_id,omitempty"`
	CreatedAt             int64  `json:"created_at"`
	UpdatedAt             int64  `json:"updated_at,omitempty"`
	FinalStatusCode       *int   `json:"final_status_code,omitempty"`
	ErrorMessage          string `json:"error_message,omitempty"`
	Fake200Detected       bool   `json:"fake200_detected"`
	Fake200Code            string `json:"fake200_code,omitempty"`
	Fake200StatusInferred  bool   `json:"fake200_status_inferred"`
	Fake200Evidence        string `json:"fake200_evidence,omitempty"`
	EffectiveStatusCode    *int   `json:"effective_status_code,omitempty"`
	FallbackSucceeded      bool   `json:"fallback_succeeded"`
	TerminalFailure        bool   `json:"terminal_failure"`
	CostUSD                float64 `json:"cost_usd"`
	ProviderChainJSON      string `json:"provider_chain_json,omitempty"`
}

// CCHProviderAttemptFact is one provider_chain attempt. It must never be
// counted as a customer request in New API usage or billing reports.
type CCHProviderAttemptFact struct {
	SourceSite         string `json:"source_site_id"`
	CCHRequestID       string `json:"cch_request_id"`
	AttemptIndex       int    `json:"attempt_index"`
	UpstreamRequestID  string `json:"upstream_request_id,omitempty"`
	StatusCode         *int   `json:"status_code,omitempty"`
	StatusCodeInferred bool   `json:"status_code_inferred"`
	Fake200Detected    bool   `json:"fake200_detected"`
	Fake200Code        string `json:"fake200_code,omitempty"`
	ErrorMessage       string `json:"error_message,omitempty"`
	RetryReason        string `json:"retry_reason,omitempty"`
	IsFinalAttempt     bool   `json:"is_final_attempt"`
}

// CCHUsageFact is copied from usage_ledger and remains an evidence record.
// New API remains the authority that recalculates quota and mutates balances.
type CCHUsageFact struct {
	SourceSite          string `json:"source_site_id"`
	RequestID           string `json:"request_id,omitempty"`
	CCHRequestID        string `json:"cch_request_id"`
	UsageLedgerID       int64  `json:"usage_ledger_id"`
	PromptTokens        int64  `json:"prompt_tokens"`
	CompletionTokens    int64  `json:"completion_tokens"`
	CacheReadTokens     int64  `json:"cache_read_tokens"`
	CacheCreationTokens int64  `json:"cache_creation_tokens"`
	CacheCreation5mTokens int64 `json:"cache_creation_5m_tokens"`
	CacheCreation1hTokens int64 `json:"cache_creation_1h_tokens"`
	CostUSD             float64 `json:"cost_usd"`
	StatusCode          *int   `json:"status_code,omitempty"`
	IsSuccess           bool   `json:"is_success"`
	CreatedAt           int64  `json:"created_at"`
	// UpdatedAt follows message_request.updated_at because usage_ledger is upserted
	// when the request is corrected after its initial insert.
	UpdatedAt           int64  `json:"updated_at"`
}

// CCHReconcileJoinEvidence preserves the four IDs needed when a read-only
// CCH mirror result is later handed to New API's reconcile endpoint. Only
// LocalRequestID is valid as the endpoint's request_id. The other fields are
// evidence for the cross-system join and must never be sent as request_id.
type CCHReconcileJoinEvidence struct {
	LocalRequestID      string `json:"local_request_id"`
	NewAPILogID         int64  `json:"new_api_log_id"`
	CCHRequestID        string `json:"cch_request_id"`
	CCHMessageRequestID int64  `json:"cch_message_request_id"`
}

func (e CCHReconcileJoinEvidence) ReconcileRequestID() string {
	return e.LocalRequestID
}

type CCHMirrorManifest struct {\n\tVersion       int    `json:"version"`\n\tGeneration    string `json:"generation"`\n\tPublishedAt   int64  `json:"published_at"`\n\tRequestFiles  []string `json:"request_files,omitempty"`\n\tAttemptFiles  []string `json:"attempt_files,omitempty"`\n\tUsageFiles    []string `json:"usage_files,omitempty"`\n\tRequestRows   int64  `json:"request_rows"`\n\tAttemptRows   int64  `json:"attempt_rows"`\n\tUsageRows     int64  `json:"usage_rows"`\n\tRequestCursor CCHMirrorCursor `json:"request_cursor"`\n\tUsageCursor   CCHMirrorCursor `json:"usage_cursor"`\n}\n\ntype CCHMirrorCursor struct {
	Stamp int64 `json:"stamp"`
	ID    int64 `json:"id"`
}

const (
	CCHRequestFactDataset = "cch_request_fact"
	CCHAttemptFactDataset = "cch_attempt_fact"
	CCHUsageFactDataset   = "cch_usage_fact"
	CCHMirrorRuleVersion  = "cch-mirror-v1"
	CCHFake200AnomalyType = "cch_fake200"
)
