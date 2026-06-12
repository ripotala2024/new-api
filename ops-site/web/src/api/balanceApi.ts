import { http } from '@/lib/http';

export interface UpstreamStation {
  id: number;
  name: string;
  type: string;
  base_url: string;
  enabled: boolean;
  latest_balance?: BalanceHistoryDetail;
  threshold?: ThresholdDetail;
}

export interface BalanceHistoryDetail {
  balance: number | null;
  quota: number | null;
  used_quota: number | null;
  currency: string;
  status: 'sufficient' | 'warning' | 'insufficient' | 'unknown';
  ts: string;
  error_msg?: string;
}

export interface ThresholdDetail {
  sufficient_min: number;
  warning_min: number;
}

export interface UpdateThresholdRequest {
  sufficient_min: number;
  warning_min: number;
}

export type StationType = 'new-api' | 'sub2api' | 'custom';

export interface CreateStationRequest {
  name: string;
  type: StationType;
  base_url: string;
  token: string;
  enabled?: boolean;
}

export interface UpdateStationRequest {
  name?: string;
  type?: StationType;
  base_url?: string;
  // 留空 = 不更换 token
  token?: string;
  enabled?: boolean;
}

const API_BASE = '/balance';

export const balanceApi = {
  async fetchStations(): Promise<UpstreamStation[]> {
    const response = await http.get(`${API_BASE}/stations`);
    if (!response.data.success) {
      throw new Error(response.data.message || 'Failed to fetch stations');
    }
    return response.data.data;
  },

  async updateThreshold(stationId: number, data: UpdateThresholdRequest): Promise<void> {
    const response = await http.put(`${API_BASE}/threshold/${stationId}`, data);
    if (!response.data.success) {
      throw new Error(response.data.message || 'Failed to update threshold');
    }
  },

  async createStation(data: CreateStationRequest): Promise<UpstreamStation> {
    const response = await http.post(`${API_BASE}/stations`, data);
    if (!response.data.success) {
      throw new Error(response.data.message || 'Failed to create station');
    }
    return response.data.data;
  },

  async updateStation(stationId: number, data: UpdateStationRequest): Promise<UpstreamStation> {
    const response = await http.put(`${API_BASE}/stations/${stationId}`, data);
    if (!response.data.success) {
      throw new Error(response.data.message || 'Failed to update station');
    }
    return response.data.data;
  },

  async deleteStation(stationId: number): Promise<void> {
    const response = await http.delete(`${API_BASE}/stations/${stationId}`);
    if (!response.data.success) {
      throw new Error(response.data.message || 'Failed to delete station');
    }
  },

  // 手动查询单站余额（source=manual），新建站点后立即验证 token / 排障用
  async pollStation(stationId: number): Promise<BalanceHistoryDetail> {
    const response = await http.post(`${API_BASE}/stations/${stationId}/poll`);
    if (!response.data.success) {
      throw new Error(response.data.message || 'Failed to poll station');
    }
    return response.data.data;
  },
};
