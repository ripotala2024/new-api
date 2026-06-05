// API client for the modeltest feature.
// Uses the shared axios instance from @/lib/http (baseURL: /api/v1).
// All paths below are relative to that base, i.e. /modeltest/...

import { http } from '@/lib/http';
import type {
  CloneSessionResponse,
  CreateSessionPayload,
  CreateSessionResponse,
  FinalizePayload,
  ListSessionsResponse,
  QuestionBankResponse,
  RevealKeyResponse,
  RunLLMPayload,
  RunLLMResponse,
  SessionDetail,
  UpdateJudgementPayload,
  UpdateQuestionsPayload,
  UpdateStepResultPayload,
} from './types';

const base = '/modeltest';

export const modeltestApi = {
  // ---------- Session ----------

  createSession(payload: CreateSessionPayload) {
    return http.post<CreateSessionResponse>(`${base}/sessions`, payload);
  },

  listSessions(params?: Record<string, string | number | undefined>) {
    return http.get<ListSessionsResponse>(`${base}/sessions`, { params });
  },

  getSession(id: number) {
    return http.get<SessionDetail>(`${base}/sessions/${id}`);
  },

  cloneSession(id: number) {
    return http.post<CloneSessionResponse>(`${base}/sessions/${id}/clone`);
  },

  revealKey(id: number) {
    return http.post<RevealKeyResponse>(`${base}/sessions/${id}/api-key`);
  },

  // ---------- Run LLM ----------

  runLLM(id: number, payload: RunLLMPayload) {
    return http.post<RunLLMResponse>(`${base}/sessions/${id}/run-llm`, payload);
  },

  // ---------- Judgement / step result / finalize ----------

  updateJudgement(stepId: number, payload: UpdateJudgementPayload) {
    return http.patch(`${base}/steps/${stepId}`, payload);
  },

  updateStepResult(id: number, payload: UpdateStepResultPayload) {
    return http.patch(`${base}/sessions/${id}/step-result`, payload);
  },

  finalize(id: number, payload: FinalizePayload) {
    return http.patch(`${base}/sessions/${id}/final`, payload);
  },

  // ---------- Question bank ----------

  getQuestions() {
    return http.get<QuestionBankResponse>(`${base}/questions`);
  },

  updateQuestions: (payload: UpdateQuestionsPayload) =>
    http.put<QuestionBankResponse>(`${base}/questions`, payload).then((r) => r.data),
};
