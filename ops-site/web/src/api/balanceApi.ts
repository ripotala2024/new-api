import axios from 'axios';

const API_BASE = '/api/v1/balance';

// ========== TypeScript 接口定义 ==========

export interface UpstreamStation {
  id: number;
  name: string;
  provider_type: string;
  balance_value: number;
  balance_currency: string;
  balance_last_update?: string;
  status: 'sufficient' | 'warning' | 'insufficient' | 'unknown';
  warning_threshold: number;
  critical_threshold: number;
  has_auto_recharge: boolean;
  enabled: boolean;
}

export interface BalanceHistoryDetail {
  id: number;
  station_id: number;
  station_name: string;
  balance_value: number;
  balance_currency: string;
  status: 'sufficient' | 'warning' | 'insufficient' | 'unknown';
  check_time: string;
}

export interface ThresholdDetail {
  station_id: number;
  station_name: string;
  warning_threshold: number;
  critical_threshold: number;
  enabled: boolean;
}

export interface UpdateThresholdRequest {
  warning_threshold: number;
  critical_threshold: number;
  enabled: boolean;
}

// ========== API 响应包装 ==========

interface ApiResponse<T> {
  success: boolean;
  message?: string;
  data?: T;
}

// ========== API 方法 ==========

/**
 * 获取所有上游站点及其余额信息
 */
export async function fetchStations(): Promise<UpstreamStation[]> {
  const response = await axios.get<ApiResponse<UpstreamStation[]>>(
    `${API_BASE}/stations`
  );

  if (!response.data.success) {
    throw new Error(response.data.message || 'Failed to fetch stations');
  }

  return response.data.data || [];
}

/**
 * 更新站点余额阈值配置
 * @param stationId - 站点ID
 * @param data - 阈值更新数据
 */
export async function updateThreshold(
  stationId: number,
  data: UpdateThresholdRequest
): Promise<void> {
  const response = await axios.put<ApiResponse<null>>(
    `${API_BASE}/threshold/${stationId}`,
    data
  );

  if (!response.data.success) {
    throw new Error(response.data.message || 'Failed to update threshold');
  }
}
