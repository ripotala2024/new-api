// 渠道列表筛选状态：组件（受控/非控）与路由层（URL search params）共用。
export type StatusFilter = 'enabled' | 'disabled' | 'all';

export interface ChannelFilters {
  keyword: string;
  status: StatusFilter;
  type: string;   // 'all' 或类型 id 字符串
  group: string;  // 'all' 或分组名
}

export const DEFAULT_CHANNEL_FILTERS: ChannelFilters = {
  keyword: '',
  status: 'enabled',
  type: 'all',
  group: 'all',
};
