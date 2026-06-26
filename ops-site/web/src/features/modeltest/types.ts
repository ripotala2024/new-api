// ops-site/web/src/features/modeltest/types.ts
export type ProviderType = 'openai' | 'openai-compatible' | 'claude' | 'gemini';
export type StepResult = 'pending' | 'pass' | 'fail' | 'skip';
export type FinalResult = 'pending' | 'pass' | 'fail';
export type FinalMode = 'auto' | 'manual';

export interface Question {
  id: string;
  category?: 'math' | 'logic' | 'code' | 'chinese' | 'general';
  prompt: string;
}

export interface QuestionBank {
  step1_identity: Question[];
  step2_intelligence: Question[];
}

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
  step_no: 1 | 2;
  seq: number;
  question_id?: string;
  prompt: string;
  response?: string;
  status_code: number;
  latency_ms: number;
  error_message?: string;
  judgement: 'pending' | 'pass' | 'fail';
  judge_note?: string;
  created_at: string;
}

export interface SessionDetail {
  session: SessionRow;
  steps: StepRow[];
}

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

export interface RunLLMResponse {
  step_id: number;
  status_code: number;
  latency_ms: number;
  response?: string;
  error_message?: string;
}
