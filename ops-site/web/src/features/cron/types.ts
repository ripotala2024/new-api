export interface JobSummary {
  name: string;
  schedule: string;
  last_run_at: string | null;
  last_status: string;
  consecutive_failures: number;
}

export interface CronRun {
  id: number;
  job_id: string;
  started_at: string;
  finished_at: string | null;
  status: string;
  err_msg: string;
}

export interface CronJobsResponse {
  success: boolean;
  data: { items: JobSummary[] };
}

export interface CronRunsResponse {
  success: boolean;
  data: { items: CronRun[]; total: number; has_more: boolean };
}
