package modeltest

type CreateSessionRequest struct {
	ProviderType string `json:"provider_type"`
	BaseURL      string `json:"base_url"`
	APIKey       string `json:"api_key"`
	Model        string `json:"model"`
	Label        string `json:"label,omitempty"`
}

type CreateSessionResponse struct {
	SessionID    int64  `json:"session_id"`
	APIKeyMasked string `json:"api_key_masked"`
	CreatedAt    string `json:"created_at"`
}

type RunLLMRequest struct {
	StepNo     int    `json:"step_no"`
	Seq        int    `json:"seq"`
	QuestionID string `json:"question_id,omitempty"`
	Prompt     string `json:"prompt"`
}

type RunLLMResponse struct {
	StepID       int64  `json:"step_id"`
	StatusCode   int    `json:"status_code"`
	LatencyMs    int64  `json:"latency_ms"`
	Response     string `json:"response,omitempty"`
	ErrorMessage string `json:"error_message,omitempty"`
}

type UpdateJudgementRequest struct {
	Judgement string `json:"judgement"`
	JudgeNote string `json:"judge_note,omitempty"`
}

type UpdateStepResultRequest struct {
	StepNo int    `json:"step_no"`
	Result string `json:"result"`
	Note   string `json:"note,omitempty"`
}

type FinalizeRequest struct {
	FinalMode   string `json:"final_mode"`
	FinalResult string `json:"final_result,omitempty"`
	FinalNote   string `json:"final_note,omitempty"`
}

type ListSessionsResponse struct {
	Total int64             `json:"total"`
	Page  int               `json:"page"`
	Size  int               `json:"size"`
	Items []ListSessionItem `json:"items"`
}

type ListSessionItem struct {
	ID            int64  `json:"id"`
	ProviderType  string `json:"provider_type"`
	BaseURL       string `json:"base_url"`
	APIKeyMasked  string `json:"api_key_masked"`
	Model         string `json:"model"`
	Label         string `json:"label"`
	Step1Result   string `json:"step1_result"`
	Step2Result   string `json:"step2_result"`
	Step3Result   string `json:"step3_result"`
	FinalResult   string `json:"final_result"`
	CreatedByName string `json:"created_by_name"`
	CreatedAt     string `json:"created_at"`
	FinalizedAt   string `json:"finalized_at,omitempty"`
}

type RevealKeyResponse struct {
	APIKey     string `json:"api_key"`
	ValidUntil string `json:"valid_until"`
}

type SessionDetailResponse struct {
	Session SessionResponse `json:"session"`
	Steps   []StepResponse  `json:"steps"`
}

type SessionResponse struct {
	ID            int64  `json:"id"`
	ProviderType  string `json:"provider_type"`
	BaseURL       string `json:"base_url"`
	APIKeyMasked  string `json:"api_key_masked"`
	Model         string `json:"model"`
	Label         string `json:"label"`
	Step1Result   string `json:"step1_result"`
	Step2Result   string `json:"step2_result"`
	Step3Result   string `json:"step3_result"`
	Step3Note     string `json:"step3_note,omitempty"`
	FinalResult   string `json:"final_result"`
	FinalMode     string `json:"final_mode,omitempty"`
	FinalNote     string `json:"final_note,omitempty"`
	FinalizedAt   string `json:"finalized_at,omitempty"`
	CreatedBy     int64  `json:"created_by"`
	CreatedByName string `json:"created_by_name"`
	CreatedAt     string `json:"created_at"`
	UpdatedAt     string `json:"updated_at"`
}

type StepResponse struct {
	ID           int64  `json:"id"`
	SessionID    int64  `json:"session_id"`
	StepNo       int    `json:"step_no"`
	Seq          int    `json:"seq"`
	QuestionID   string `json:"question_id,omitempty"`
	Prompt       string `json:"prompt"`
	Response     string `json:"response,omitempty"`
	RawBody      string `json:"raw_body,omitempty"`
	StatusCode   int    `json:"status_code"`
	LatencyMs    int64  `json:"latency_ms"`
	ErrorMessage string `json:"error_message,omitempty"`
	Judgement    string `json:"judgement"`
	JudgeNote    string `json:"judge_note,omitempty"`
	CreatedAt    string `json:"created_at"`
}

type QuestionBankResponse struct {
	Step1Identity      []QuestionItem `json:"step1_identity"`
	Step2Intelligence  []QuestionItem `json:"step2_intelligence"`
	Step3OutputControl []QuestionItem `json:"step3_output_control"`
}

type QuestionItem struct {
	ID       string `json:"id"`
	Category string `json:"category,omitempty"`
	Prompt   string `json:"prompt"`
}

type UpdateQuestionsRequest struct {
	Step1Identity      []QuestionItem `json:"step1_identity"`
	Step2Intelligence  []QuestionItem `json:"step2_intelligence"`
	Step3OutputControl []QuestionItem `json:"step3_output_control"`
}

type ErrorResponse struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Details any    `json:"details,omitempty"`
}
