import { Button, Modal, Spin, Table, message } from 'antd';
import type { ColumnsType } from 'antd/es/table';
import { useCallback, useEffect, useState } from 'react';
import { Link, useParams } from 'react-router-dom';
import DimensionBars from '../components/DimensionBars';
import TokenAuditTable from '../components/TokenAuditTable';
import VerdictTag from '../components/VerdictTag';
import { fetchDetail, fetchRunRaw } from '../lib/api';
import {
  formatFullTime,
  formatLatency,
  formatPercent,
  formatRatio,
  formatScore,
  formatTime,
} from '../lib/format';
import { useSession } from '../lib/session-context';
import type { DetailResponse, RunView } from '../lib/types';
import { DEPTH_LABELS, runTone } from '../lib/verdict';

export default function Detail() {
  const { tier = '', model = '' } = useParams();
  const { isAdmin } = useSession();
  const [data, setData] = useState<DetailResponse | null>(null);
  const [loading, setLoading] = useState(true);
  const [raw, setRaw] = useState<string | null>(null);

  const load = useCallback(async () => {
    setLoading(true);
    try {
      setData(await fetchDetail(tier, model));
    } catch (e) {
      message.error(e instanceof Error ? e.message : '加载失败');
    } finally {
      setLoading(false);
    }
  }, [tier, model]);

  useEffect(() => {
    void load();
  }, [load]);

  if (loading) {
    return (
      <div className="ccp-page" style={{ display: 'grid', placeItems: 'center', minHeight: 300 }}>
        <Spin />
      </div>
    );
  }
  if (!data) {
    return (
      <div className="ccp-page">
        <div className="empty">未找到该组合的数据</div>
      </div>
    );
  }

  // 最新的深测记录提供 11 维与 tokenAudit；最新的浅测提供归因。
  const latestDeep = data.deep_trend[0] ?? null;
  const latestShallow = data.shallow_trend[0] ?? null;
  const latest = data.recent[0] ?? null;

  return (
    <div className="ccp-page">
      <div className="breadcrumb">
        <Link to="/">总览看板</Link> › {tier} / {model}
      </div>

      <div className="page-head">
        <h2 className="page-title" style={{ fontFamily: 'var(--mono)', fontSize: 18 }}>
          {model}
        </h2>
        <span className="tag tier">{tier}</span>
        <VerdictTag run={latest} />
      </div>

      <div className="kpis">
        <Kpi label="最新总分" value={formatScore(latest?.total_score)} sub={latest ? DEPTH_LABELS[latest.depth] : undefined} />
        <Kpi
          label="实际倍率"
          value={isAdmin ? formatRatio(latestDeep?.token_audit?.overallRatio) : '—'}
          sub={isAdmin ? '仅深测提供' : '登录后可见'}
        />
        <Kpi
          label="缓存命中率"
          value={isAdmin ? formatPercent(latestDeep?.token_audit?.cacheHitRate) : '—'}
          sub={isAdmin ? undefined : '登录后可见'}
        />
        {/* 浅测响应不含任何延迟字段（实测确认），故这里对浅测恒为 —。
            标出"仅深测提供"避免被当成故障。 */}
        <Kpi
          label="首字延迟"
          value={formatLatency(latest?.latency_ms)}
          sub={latest?.latency_ms === undefined ? '仅深测提供' : undefined}
        />
      </div>

      {/* 浅深必须分成两张图：浅测 100 只代表归因一维满分，
          深测 100 是 11 维满分，画在一起会误导 */}
      <TrendCard
        title="浅测趋势（指纹归因）"
        note="仅反映模型是否被替换，满分代表归因与声称一致"
        runs={data.shallow_trend}
      />
      <TrendCard
        title="深测趋势（11 维综合）"
        note="满分代表 11 个维度全部通过，与浅测分数不可直接比较"
        runs={data.deep_trend}
      />

      {latestShallow?.attribution && (
        <div className="card">
          <div className="card-head">
            <span className="card-title">指纹归因结论</span>
            <span className="spacer" />
            <span className="muted">{formatFullTime(latestShallow.started_at)}</span>
          </div>
          <div className="card-body">
            <div className="dim-row">
              <span className="dim-name">预测模型</span>
              <span style={{ fontFamily: 'var(--mono)' }}>
                {latestShallow.attribution.prediction}
              </span>
              <span className="muted">{latestShallow.attribution.probability}%</span>
            </div>
            <div className="dim-row">
              <span className="dim-name">家族判定</span>
              <span>
                {latestShallow.attribution.family} · {latestShallow.attribution.familyProbability}%
              </span>
            </div>
            <div className="dim-row">
              <span className="dim-name">是否被换</span>
              <span style={{ color: latestShallow.attribution.swapSuspected ? 'var(--st-down)' : undefined }}>
                {latestShallow.attribution.swapSuspected ? '疑似被替换' : '未发现替换'}
              </span>
            </div>
            <div className="dim-row" style={{ alignItems: 'flex-start' }}>
              <span className="dim-name">概率分布</span>
              <span>
                {latestShallow.attribution.top
                  .filter((t) => t.probability > 0)
                  .map((t) => `${t.model} ${t.probability}%`)
                  .join(' · ')}
              </span>
            </div>
            {latestShallow.attribution.reason && (
              <div className="muted" style={{ marginTop: 10, lineHeight: 1.7 }}>
                {latestShallow.attribution.reason}
              </div>
            )}
          </div>
        </div>
      )}

      {/* 以下两张卡仅管理员：未登录时后端不下发 scores / token_audit，
          故这里按"键不存在就不渲染"处理，不做默认值兜底 */}
      {isAdmin && latestDeep?.scores && (
        <div className="card">
          <div className="card-head">
            <span className="card-title">11 维评分明细</span>
            <span className="spacer" />
            <span className="muted">{formatFullTime(latestDeep.started_at)}</span>
          </div>
          <DimensionBars scores={latestDeep.scores} />
        </div>
      )}

      {isAdmin && latestDeep?.token_audit && (
        <div className="card">
          <div className="card-head">
            <span className="card-title">Token 用量审计</span>
          </div>
          <TokenAuditTable audit={latestDeep.token_audit} />
        </div>
      )}

      <HistoryCard runs={data.recent} isAdmin={isAdmin} onViewRaw={setRaw} />

      <Modal
        open={raw !== null}
        title="cctest 原始响应"
        footer={null}
        width={720}
        onCancel={() => setRaw(null)}
      >
        <pre style={{ maxHeight: 460, overflow: 'auto', fontSize: 12 }}>{raw}</pre>
      </Modal>
    </div>
  );
}

function TrendCard({ title, note, runs }: { title: string; note: string; runs: RunView[] }) {
  if (runs.length === 0) {
    return (
      <div className="card">
        <div className="card-head">
          <span className="card-title">{title}</span>
        </div>
        <div className="empty">暂无数据</div>
      </div>
    );
  }

  // 后端倒序返回，转正序让最新在右
  const points = [...runs].reverse();

  return (
    <div className="card">
      <div className="card-head">
        <span className="card-title">{title}</span>
        <span className="spacer" />
        <span className="muted">{note}</span>
      </div>
      <div className="trend">
        {points.map((run) => (
          <i
            key={run.id}
            className={runTone(run)}
            style={{ height: `${Math.max(run.total_score ?? 4, 4)}%` }}
            title={`${formatTime(run.started_at)} · ${formatScore(run.total_score)} 分`}
          />
        ))}
      </div>
      <div className="trend-axis">
        <span>{formatTime(points[0]?.started_at)}</span>
        <span>{formatTime(points[points.length - 1]?.started_at)}</span>
      </div>
    </div>
  );
}

function HistoryCard({
  runs,
  isAdmin,
  onViewRaw,
}: {
  runs: RunView[];
  isAdmin: boolean;
  onViewRaw: (raw: string) => void;
}) {
  const columns: ColumnsType<RunView> = [
    { title: '时间', dataIndex: 'started_at', key: 'time', render: (v: number) => formatTime(v) },
    {
      title: '深度',
      dataIndex: 'depth',
      key: 'depth',
      render: (v: string) => DEPTH_LABELS[v] ?? v,
    },
    { title: '判定', key: 'verdict', render: (_, r) => <VerdictTag run={r} /> },
    {
      title: '总分',
      dataIndex: 'total_score',
      key: 'score',
      render: (v?: number) => formatScore(v),
    },
    {
      title: '延迟',
      dataIndex: 'latency_ms',
      key: 'latency',
      render: (v?: number) => formatLatency(v),
    },
    {
      // 浅测没有 tokenAudit，这一列对浅测行天然为空。
      // 这是 cctest 的硬约束，不是数据缺失。
      title: '倍率',
      key: 'ratio',
      render: (_, r) => formatRatio(r.token_audit?.overallRatio),
    },
  ];

  if (isAdmin) {
    columns.push({
      title: '',
      key: 'raw',
      render: (_, r) => (
        <Button
          size="small"
          type="link"
          onClick={async () => {
            try {
              onViewRaw(await fetchRunRaw(r.id));
            } catch (e) {
              message.error(e instanceof Error ? e.message : '获取失败');
            }
          }}
        >
          原始 JSON
        </Button>
      ),
    });
  }

  return (
    <div className="card">
      <div className="card-head">
        <span className="card-title">历史检测记录</span>
        <span className="spacer" />
        <span className="muted">近 {runs.length} 次</span>
      </div>
      <Table<RunView>
        size="small"
        rowKey="id"
        pagination={false}
        columns={columns}
        dataSource={runs}
      />
    </div>
  );
}

function Kpi({ label, value, sub }: { label: string; value: string; sub?: string }) {
  return (
    <div className="kpi">
      <div className="kpi-label">{label}</div>
      <div className="kpi-value">{value}</div>
      {sub && <div className="kpi-sub">{sub}</div>}
    </div>
  );
}
