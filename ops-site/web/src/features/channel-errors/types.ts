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

// ---- 全局报错大屏（GET /errors/summary）----

export interface ErrorSummaryParams {
  source?: SourceFilter;
  start_time?: number; // epoch 秒
  end_time?: number;
  bucket_sec?: number;
  top_n?: number;
}

export interface ChannelErrorCount {
  channel_id: number;
  count: number;
}

export interface CodeErrorCount {
  error_code: string;
  count: number;
}

export interface TrendPoint {
  bucket_start: string;
  error_code: string;
  count: number;
}

export interface ErrorSummary {
  total: number;
  distinct_channels: number;
  distinct_codes: number;
  channels: ChannelErrorCount[];
  codes: CodeErrorCount[];
  trend: TrendPoint[];
}
