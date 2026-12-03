package dto

// ClaudeAdvisorChannelPolicy is intentionally opt-in. A capability is a
// provider-specific attestation, not an assertion that every model or
// provider behind the channel is compatible.
type ClaudeAdvisorChannelPolicy struct {
	Enabled bool `json:"enabled"`
	Capabilities []ClaudeAdvisorCapability `json:"capabilities,omitempty"`
}

type ClaudeAdvisorCapability struct {
	ExecutorModel string `json:"executor_model"`
	AdvisorModel string `json:"advisor_model"`
	// Explicit alternative IDs reported by this validated provider for
	// the same authorized billing model; never infer these from a suffix.
	ServedModels []string `json:"served_models,omitempty"`
	MaxUses int64 `json:"max_uses"`
	MaxInputTokens int64 `json:"max_input_tokens"`
	MaxOutputTokens int64 `json:"max_output_tokens"`
	// An operator-verified reservation for a bounded expression-based
	// price. Zero disables this price mode until its risk budget is known.
	ExpressionReserveQuota int `json:"expression_reserve_quota,omitempty"`
	VerifiedAt int64 `json:"verified_at,omitempty"`
	EvidenceRef string `json:"evidence_ref,omitempty"`
	Fingerprint string `json:"fingerprint,omitempty"`
}
