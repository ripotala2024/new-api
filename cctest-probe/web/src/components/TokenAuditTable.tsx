import { Table } from 'antd';
import type { ColumnsType } from 'antd/es/table';
import { formatCost, formatPercent, formatRatio } from '../lib/format';
import type { TokenAudit } from '../lib/types';

type AuditRow = Record<string, number | string>;

/**
 * Token 用量审计。仅深测有，且仅管理员可见——
 * 这里暴露的是我们的成本结构，属内部运营数据。
 */
export default function TokenAuditTable({ audit }: { audit: TokenAudit }) {
  const rows = audit.rows ?? [];

  // 列按实际数据的键推导：cctest 可能调整 rows 的字段，
  // 写死列名会在他们改动时丢信息。
  const keys = rows.length > 0 ? Object.keys(rows[0]) : [];
  const columns: ColumnsType<AuditRow> = keys.map((k) => ({
    title: ROW_LABELS[k] ?? k,
    dataIndex: k,
    key: k,
    render: (v: number | string) =>
      typeof v === 'number' && k.toLowerCase().includes('cost') ? formatCost(v) : v,
  }));

  return (
    <>
      <div className="dim-grid" style={{ gridTemplateColumns: '1fr 1fr' }}>
        <div className="dim-row">
          <span className="dim-name">实际倍率</span>
          <span className="spacer" />
          <span className={`dim-value ${(audit.overallRatio ?? 0) > 1.2 ? 'mid' : ''}`}>
            {formatRatio(audit.overallRatio)}
          </span>
        </div>
        <div className="dim-row">
          <span className="dim-name">缓存命中</span>
          <span className="spacer" />
          <span className="dim-value">{formatPercent(audit.cacheHitRate)}</span>
        </div>
        <div className="dim-row">
          <span className="dim-name">实付</span>
          <span className="spacer" />
          <span className="dim-value">{formatCost(audit.totalCost)}</span>
        </div>
        <div className="dim-row">
          <span className="dim-name">基线</span>
          <span className="spacer" />
          <span className="dim-value">{formatCost(audit.baselineTotalCost)}</span>
        </div>
      </div>

      {rows.length > 0 && (
        <Table<AuditRow>
          size="small"
          pagination={false}
          columns={columns}
          dataSource={rows.map((r, i) => ({ ...r, key: i }))}
          style={{ margin: '0 18px 14px' }}
        />
      )}

      {audit.anomalies && audit.anomalies.length > 0 && (
        <div className="notebox">
          检出 {audit.anomalies.length} 项异常：
          {audit.anomalies.map((a, i) => (
            <div key={i}>· {a}</div>
          ))}
        </div>
      )}
    </>
  );
}

const ROW_LABELS: Record<string, string> = {
  round: '轮次',
  inputTokens: '输入',
  outputTokens: '输出',
  cacheWriteTokens: '缓存写',
  cacheReadTokens: '缓存读',
  cost: '费用',
};
