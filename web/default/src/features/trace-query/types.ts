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
}

export interface TraceQueryResponse {
  token_id: number;
  session_id: string;
  traces: TraceRecord[];
  count: number;
}
