import axios from 'axios';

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

const API_BASE = '/api/v1/balance';

export const balanceApi = {
  async fetchStations(): Promise<UpstreamStation[]> {
    const response = await axios.get(`${API_BASE}/stations`);
    if (!response.data.success) {
      throw new Error(response.data.message || 'Failed to fetch stations');
    }
    return response.data.data;
  },

  async updateThreshold(stationId: number, data: UpdateThresholdRequest): Promise<void> {
    const response = await axios.put(`${API_BASE}/threshold/${stationId}`, data);
    if (!response.data.success) {
      throw new Error(response.data.message || 'Failed to update threshold');
    }
  },
};
