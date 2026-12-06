export interface TraceRecord {
  request: any;
  response: any;
  flow_id: string;
  /** Seconds, not milliseconds. */
  duration: number;
  timestamp: string;
  token_id?: number;
  session_id?: string;
  instance_id?: string;
  /** HTTP status of the relayed request. Absent on records written before it was captured. */
  status?: number;
  token_name?: string;
  token_key?: string;
  /** Source OSS object key, supplied by the backend so downloads never guess the path. */
  object_key?: string;
}

export interface TraceQueryResponse {
  success: boolean;
  traces: TraceRecord[];
  count: number;
  source: string;
  message?: string;
  pending_hint?: string;
}

export interface TraceListParams {
  token_id?: number;
  token_name?: string;
  token_key?: string;
  session_id?: string;
  start_time?: number;
  end_time?: number;
  limit?: number;
}
