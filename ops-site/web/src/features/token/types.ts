// ops-site/web/src/features/token/types.ts
export interface TokenDTO {
  id: number;
  key: string;
  user_id: number;
  username: string;
  status: number; // 1=enabled, 2=disabled
  quota: number;
  used_quota: number;
  created_time: number;
  expired_time?: number;
}

export interface TokenListResponse {
  success: boolean;
  data: TokenDTO[];
  total: number;
  page: number;
  page_size: number;
}

export interface TokenQueryParams {
  user_id?: number;
  username?: string;
  status?: number;
  quota_min?: number;
  quota_max?: number;
  created_after?: number;
  created_before?: number;
  page: number;
  page_size: number;
}

export interface UpdateQuotaRequest {
  quota: number;
}

export interface WriteResponse {
  success: boolean;
  data: {
    token_id: number;
    status?: number;
    quota?: number;
  };
}
