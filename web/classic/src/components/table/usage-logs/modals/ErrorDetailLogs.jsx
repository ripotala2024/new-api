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

import React, { useMemo } from 'react';
import { Table, Empty, Spin, Typography, Tooltip } from '@douyinfe/semi-ui';

const { Text } = Typography;

// 下钻单个 IP 最多返回条数，需与后端 errorDetailLogsLimit 保持一致。
const LOGS_LIMIT = 500;
// 时间分布图桶数。
const BUCKET_COUNT = 24;

// 秒级时间戳格式化为 本地 时间字符串。
const fmtTime = (sec) => {
  const n = Number(sec) || 0;
  if (n <= 0) return '-';
  const d = new Date(n * 1000);
  const p = (x) => String(x).padStart(2, '0');
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())} ${p(d.getHours())}:${p(d.getMinutes())}:${p(d.getSeconds())}`;
};

// buildTimeBuckets 把逐条 created_at 均分到 BUCKET_COUNT 个桶。
// 桶越集中（少数相邻桶占绝大多数）说明错误越连续；越平铺说明越分散。
const buildTimeBuckets = (rows) => {
  const ts = rows.map((r) => Number(r.created_at) || 0).filter((n) => n > 0);
  if (ts.length === 0) return { buckets: [], min: 0, max: 0 };
  const min = Math.min(...ts);
  const max = Math.max(...ts);
  const span = Math.max(max - min, 1);
  const buckets = new Array(BUCKET_COUNT).fill(0);
  ts.forEach((t) => {
    let idx = Math.floor(((t - min) / span) * BUCKET_COUNT);
    if (idx >= BUCKET_COUNT) idx = BUCKET_COUNT - 1;
    buckets[idx] += 1;
  });
  return { buckets, min, max };
};

// 时间分布迷你柱状图：柱高按最大桶归一化，直观看时间轴上的聚集/分散形态。
const TimeHistogram = ({ rows, t }) => {
  const { buckets, min, max } = useMemo(() => buildTimeBuckets(rows), [rows]);
  if (buckets.length === 0) return null;
  const peak = Math.max(...buckets, 1);
  return (
    <div style={{ marginBottom: 12 }}>
      <div style={{ display: 'flex', justifyContent: 'space-between', fontSize: 11, color: 'var(--semi-color-text-2)', marginBottom: 5 }}>
        <span>{t('错误时间分布')}</span>
        <span>{t('时间跨度')} {fmtTime(min)} ~ {fmtTime(max)}</span>
      </div>
      <div style={{ display: 'flex', alignItems: 'flex-end', gap: 2, height: 42 }}>
        {buckets.map((n, i) => (
          <Tooltip key={i} content={`${n}`} position='top'>
            <div
              style={{
                flex: 1,
                height: `${(n / peak) * 100}%`,
                minHeight: n > 0 ? 3 : 0,
                background: n > 0 ? 'var(--semi-color-danger)' : 'transparent',
                borderRadius: '2px 2px 0 0',
                transition: 'height .2s',
              }}
            />
          </Tooltip>
        ))}
      </div>
    </div>
  );
};

// ErrorDetailLogs 行内展开区：时间分布图 + 逐条错误明细表。
// state 形如 { loading, rows, error }，由 hook 的 errorDetailLogsMap[ip] 提供。
const ErrorDetailLogs = ({ state, t }) => {
  const s = state || {};
  const rows = Array.isArray(s.rows) ? s.rows : [];

  const columns = useMemo(
    () => [
      {
        title: t('时间'),
        dataIndex: 'created_at',
        width: 165,
        render: (v) => (
          <Text style={{ fontFamily: 'ui-monospace, Menlo, Consolas, monospace', fontSize: 12 }}>
            {fmtTime(v)}
          </Text>
        ),
      },
      { title: t('模型名称'), dataIndex: 'model_name', render: (v) => v || <Text type='tertiary'>-</Text> },
      {
        title: t('状态码'),
        dataIndex: 'status_code',
        width: 80,
        align: 'right',
        render: (v) => (Number(v) > 0 ? v : <Text type='tertiary'>-</Text>),
      },
      {
        title: t('请求 ID'),
        dataIndex: 'request_id',
        render: (v) =>
          v ? (
            <Text style={{ fontFamily: 'ui-monospace, Menlo, Consolas, monospace', fontSize: 12 }} ellipsis={{ showTooltip: true }}>
              {v}
            </Text>
          ) : (
            <Text type='tertiary'>-</Text>
          ),
      },
      {
        title: t('错误详情'),
        dataIndex: 'content',
        render: (v) =>
          v ? (
            <Tooltip content={<div style={{ maxWidth: 480, wordBreak: 'break-all' }}>{v}</div>} position='top'>
              <Text ellipsis={{ showTooltip: false }} style={{ maxWidth: 260, display: 'inline-block' }}>
                {v}
              </Text>
            </Tooltip>
          ) : (
            <Text type='tertiary'>-</Text>
          ),
      },
    ],
    [t],
  );

  if (s.loading) {
    return (
      <div style={{ textAlign: 'center', padding: '20px 0' }}>
        <Spin />
      </div>
    );
  }
  if (rows.length === 0) {
    return <Empty title={t('暂无数据')} style={{ padding: '20px 0' }} />;
  }

  return (
    <div style={{ padding: '4px 8px 8px' }}>
      <TimeHistogram rows={rows} t={t} />
      {rows.length >= LOGS_LIMIT && (
        <div style={{ fontSize: 11, color: 'var(--semi-color-warning)', marginBottom: 6 }}>
          {t('错误条数较多，仅显示最早的前 500 条')}
        </div>
      )}
      <Table
        columns={columns}
        dataSource={rows}
        rowKey={(r) => r.id}
        pagination={rows.length > 20 ? { pageSize: 20 } : false}
        size='small'
      />
    </div>
  );
};

export default ErrorDetailLogs;
