// TS types for the modeltest feature.
// Field names are snake_case to match backend JSON tags directly.

export type ProviderType = 'openai' | 'openai-compatible' | 'claude' | 'gemini';
export type StepResult = 'pending' | 'pass' | 'fail' | 'skip';
export type FinalResult = 'pending' | 'pass' | 'fail' | 'skip';
export type FinalMode = 'auto' | 'manual';
export type Judgement = 'pending' | 'pass' | 'fail';

// ---------- Question bank ----------

// QuestionItem mirrors backend handler/modeltest.QuestionItem (D5).
export interface QuestionItem {
  id: string;
  category?: 'math' | 'logic' | 'code' | 'chinese' | 'general';
  prompt: string;
}

// QuestionBankResponse mirrors backend handler/modeltest.QuestionBankResponse (D5)
// returned by GET /questions and PUT /questions.
export interface QuestionBankResponse {
  step1_identity: QuestionItem[];
  step2_intelligence: QuestionItem[];
  step3_output_control: QuestionItem[];
}

// UpdateQuestionsPayload mirrors backend handler/modeltest.UpdateQuestionsRequest (D5).
export interface UpdateQuestionsPayload {
  step1_identity: QuestionItem[];
  step2_intelligence: QuestionItem[];
  step3_output_control: QuestionItem[];
}

// QuestionBank kept as alias for backward-friendly naming (same shape).
export type QuestionBank = QuestionBankResponse;

// ---------- Session / Step rows ----------

export interface SessionRow {
  id: number;
  provider_type: ProviderType;
  base_url: string;
  api_key_masked: string;
  model: string;
  label: string;
  step1_result: StepResult;
  step2_result: StepResult;
  step3_result: StepResult;
  step3_note?: string;
  final_result: FinalResult;
  final_mode?: FinalMode;
  final_note?: string;
  finalized_at?: string;
  created_by_name: string;
  created_at: string;
}

export interface StepRow {
  id: number;
  session_id: number;
  step_no: 1 | 2 | 3;
  seq: number;
  question_id?: string;
  prompt: string;
  response?: string;
  status_code: number;
  latency_ms: number;
  error_message?: string;
  judgement: Judgement;
  judge_note?: string;
  created_at: string;
}

export interface SessionDetail {
  session: SessionRow;
  steps: StepRow[];
}

// ---------- Request payloads ----------

export interface CreateSessionPayload {
  provider_type: ProviderType;
  base_url: string;
  api_key: string;
  model: string;
  label?: string;
}

export interface RunLLMPayload {
  step_no: 1 | 2;
  seq: number;
  question_id?: string;
  prompt: string;
}

export interface UpdateJudgementPayload {
  judgement: Judgement;
  judge_note?: string;
}

export interface UpdateStepResultPayload {
  step_no: 1 | 2 | 3;
  result: StepResult;
  note?: string;
}

export interface FinalizePayload {
  final_mode: FinalMode;
  final_result?: 'pass' | 'fail' | 'skip';
  final_note?: string;
}

// ---------- Response shapes ----------

export interface CreateSessionResponse {
  session_id: number;
  api_key_masked: string;
  created_at: string;
}

export interface ListSessionsResponse {
  total: number;
  page: number;
  size: number;
  items: SessionRow[];
}

export interface RunLLMResponse {
  step_id: number;
  status_code: number;
  latency_ms: number;
  response?: string;
  error_message?: string;
}

export interface RevealKeyResponse {
  api_key: string;
  valid_until: string;
}

export interface CloneSessionResponse {
  session_id: number;
  created_at: string;
}

export interface ApiError {
  code: string;
  message: string;
  details?: string;
}
