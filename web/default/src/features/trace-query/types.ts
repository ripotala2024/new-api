export interface TraceRecord {
  request: any;
  response: any;
  flow_id: string;
  duration: number;
  timestamp: string;
  token_id?: number;
  session_id?: string;
  instance_id?: string;
}

export interface TraceQueryResponse {
  token_id: number;
  session_id: string;
  traces: TraceRecord[];
  count: number;
}
