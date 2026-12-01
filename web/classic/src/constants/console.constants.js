/*
Copyright (C) 2025 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/

import dayjs from 'dayjs';

// ========== 日期预设常量 ==========
export const DATE_RANGE_PRESETS = [
  {
    text: '今天',
    start: () => dayjs().startOf('day').toDate(),
    end: () => dayjs().endOf('day').toDate(),
  },
  {
    text: '近 7 天',
    start: () => dayjs().subtract(6, 'day').startOf('day').toDate(),
    end: () => dayjs().endOf('day').toDate(),
  },
  {
    text: '本周',
    start: () => dayjs().startOf('week').toDate(),
    end: () => dayjs().endOf('week').toDate(),
  },
  {
    text: '近 30 天',
    start: () => dayjs().subtract(29, 'day').startOf('day').toDate(),
    end: () => dayjs().endOf('day').toDate(),
  },
  {
    text: '本月',
    start: () => dayjs().startOf('month').toDate(),
    end: () => dayjs().endOf('month').toDate(),
  },
];

// ========== 使用日志时间预设 ==========
// 分钟、小时、天是截至当前时刻的滚动窗口；今天、昨天按自然日对齐；本周、本月与 DATE_RANGE_PRESETS 一致。
export const USAGE_LOG_DATE_RANGE_PRESETS = [
  {
    key: '5m',
    text: '5分钟',
    range: (now) => [now.subtract(5, 'minute'), now],
  },
  {
    key: '30m',
    text: '30分钟',
    range: (now) => [now.subtract(30, 'minute'), now],
  },
  {
    key: '1h',
    text: '1小时',
    range: (now) => [now.subtract(1, 'hour'), now],
  },
  {
    key: '3h',
    text: '3小时',
    range: (now) => [now.subtract(3, 'hour'), now],
  },
  {
    key: '12h',
    text: '12小时',
    range: (now) => [now.subtract(12, 'hour'), now],
  },
  {
    key: '24h',
    text: '24小时',
    range: (now) => [now.subtract(24, 'hour'), now],
  },
  {
    key: '2d',
    text: '2天',
    range: (now) => [now.subtract(2 * 24, 'hour'), now],
  },
  {
    key: '7d',
    text: '7天',
    range: (now) => [now.subtract(7 * 24, 'hour'), now],
  },
  {
    key: '30d',
    text: '30天',
    range: (now) => [now.subtract(30 * 24, 'hour'), now],
  },
  {
    key: 'today',
    text: '今天',
    range: (now) => [now.startOf('day'), now],
  },
  {
    key: 'yesterday',
    text: '昨天',
    range: (now) => [
      now.subtract(1, 'day').startOf('day'),
      now.subtract(1, 'day').endOf('day'),
    ],
  },
  {
    key: 'week',
    text: '本周',
    range: (now) => [now.startOf('week'), now.endOf('week')],
  },
  {
    key: 'month',
    text: '本月',
    range: (now) => [now.startOf('month'), now.endOf('month')],
  },
];

export const DEFAULT_USAGE_LOG_DATE_RANGE_PRESET = '1h';

// 按调用时刻把预设换算成 [开始, 结束] 的 Date 数组。
export const resolveUsageLogDateRange = (presetKey) => {
  const preset = USAGE_LOG_DATE_RANGE_PRESETS.find(
    (item) => item.key === presetKey,
  );
  return preset.range(dayjs()).map((date) => date.toDate());
};
