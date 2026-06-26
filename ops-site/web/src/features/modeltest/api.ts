// ops-site/web/src/features/modeltest/api.ts
import { http } from '@/lib/http';
import type {
  CreateSessionPayload,
  QuestionBank,
  RunLLMPayload,
  RunLLMResponse,
  SessionDetail,
  SessionRow,
} from './types';

const base = '/modeltest';

export const modeltestApi = {
  createSession(p: CreateSessionPayload) {
    return http.post<{ session_id: number; api_key_masked: string; created_at: string }>(
      `${base}/sessions`,
      p,
    );
  },

  listSessions(params: Record<string, string | number | undefined>) {
    return http.get<{ total: number; page: number; size: number; items: SessionRow[] }>(
      `${base}/sessions`,
      { params },
    );
  },

  getSession(id: number) {
    return http.get<SessionDetail>(`${base}/sessions/${id}`);
  },

  cloneSession(id: number) {
    return http.post<{ session_id: number; created_at: string }>(`${base}/sessions/${id}/clone`);
  },

  revealKey(id: number) {
    return http.post<{ api_key: string; valid_until: string }>(`${base}/sessions/${id}/api-key`);
  },

  runLLM(id: number, p: RunLLMPayload) {
    return http.post<RunLLMResponse>(`${base}/sessions/${id}/run-llm`, p);
  },

  updateJudgement(
    stepId: number,
    judgement: 'pass' | 'fail' | 'pending',
    judge_note?: string,
  ) {
    return http.patch(`${base}/steps/${stepId}/judgement`, { judgement, judge_note });
  },

  finalizeSession(
    id: number,
    payload: { final_result: 'pass' | 'fail'; final_mode: 'manual'; final_note?: string },
  ) {
    return http.post(`${base}/sessions/${id}/finalize`, payload);
  },

  getQuestions() {
    return http.get<QuestionBank>(`${base}/questions`);
  },

  putQuestions(qb: QuestionBank) {
    return http.put(`${base}/questions`, qb);
  },
};
