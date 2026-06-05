export interface ErrorAggregation {
  id: number;
  channel_id: number;
  error_code: string;
  source: 'mainstation' | 'probe';
  window_start: string;
  window_end: string;
  count: number;
  sample: string;
  updated_at: string;
}

export interface ErrorListResponse {
  items: ErrorAggregation[];
  total: number;
  page: number;
  page_size: number;
  total_pages: number;
}

export interface ErrorListParams {
  channel_id: number;
  source?: 'mainstation' | 'probe' | '';
  start_time?: number;
  end_time?: number;
  page?: number;
  page_size?: number;
}

export type TimeRange = '1h' | '6h' | '24h' | '7d';
export type SourceFilter = '' | 'mainstation' | 'probe';
