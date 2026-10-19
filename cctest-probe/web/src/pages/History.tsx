import { Spin, Table, message } from 'antd';
import type { ColumnsType } from 'antd/es/table';
import { useCallback, useEffect, useState } from 'react';
import { Link } from 'react-router-dom';
import VerdictTag from '../components/VerdictTag';
import { fetchHistory } from '../lib/api';
import { formatLatency, formatRatio, formatScore, formatTime } from '../lib/format';
import type { RunView } from '../lib/types';
import { DEPTH_LABELS } from '../lib/verdict';

/** 跨档位的全局记录流。仅管理员可见，由 RequireAdmin 守卫。 */
export default function History() {
  const [runs, setRuns] = useState<RunView[]>([]);
  const [loading, setLoading] = useState(true);

  const load = useCallback(async () => {
    setLoading(true);
    try {
      const { runs } = await fetchHistory();
      setRuns(runs);
    } catch (e) {
      message.error(e instanceof Error ? e.message : '加载失败');
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    void load();
  }, [load]);

  const columns: ColumnsType<RunView> = [
    { title: '时间', dataIndex: 'started_at', key: 'time', render: (v: number) => formatTime(v) },
    { title: '档位', dataIndex: 'tier_id', key: 'tier' },
    {
      title: '模型',
      dataIndex: 'model',
      key: 'model',
      render: (v: string, r) => (
        <Link to={`/detail/${r.tier_id}/${encodeURIComponent(v)}`} style={{ fontFamily: 'var(--mono)' }}>
          {v}
        </Link>
      ),
    },
    { title: '深度', dataIndex: 'depth', key: 'depth', render: (v: string) => DEPTH_LABELS[v] ?? v },
    { title: '判定', key: 'verdict', render: (_, r) => <VerdictTag run={r} /> },
    { title: '总分', dataIndex: 'total_score', key: 'score', render: (v?: number) => formatScore(v) },
    { title: '延迟', dataIndex: 'latency_ms', key: 'latency', render: (v?: number) => formatLatency(v) },
    { title: '倍率', key: 'ratio', render: (_, r) => formatRatio(r.token_audit?.overallRatio) },
    {
      title: '失败原因',
      dataIndex: 'error_message',
      key: 'error',
      ellipsis: true,
      render: (v?: string) => v ?? '—',
    },
  ];

  if (loading) {
    return (
      <div className="ccp-page" style={{ display: 'grid', placeItems: 'center', minHeight: 300 }}>
        <Spin />
      </div>
    );
  }

  return (
    <div className="ccp-page">
      <div className="page-head">
        <h2 className="page-title">检测历史</h2>
        <span className="muted">全部档位 · 近 {runs.length} 条</span>
      </div>

      <div className="card">
        <Table<RunView> size="small" rowKey="id" pagination={{ pageSize: 20 }} columns={columns} dataSource={runs} />
      </div>
    </div>
  );
}
