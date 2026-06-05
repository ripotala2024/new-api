import { apiFetch } from '@/lib/apiFetch';
import type { CronJobsResponse, CronRunsResponse } from './types';

const BASE_URL = '/api/v1';

export async function fetchCronJobs(): Promise<CronJobsResponse> {
  const res = await apiFetch(`${BASE_URL}/cron-jobs`);
  if (!res.ok) throw new Error(`fetch cron-jobs failed: ${res.status}`);
  return res.json();
}

export async function fetchCronRuns(
  jobId?: string,
  limit = 20,
  offset = 0
): Promise<CronRunsResponse> {
  const params = new URLSearchParams({ limit: String(limit), offset: String(offset) });
  if (jobId) params.set('job_id', jobId);
  const res = await apiFetch(`${BASE_URL}/cron-runs?${params}`);
  if (!res.ok) throw new Error(`fetch cron-runs failed: ${res.status}`);
  return res.json();
}
