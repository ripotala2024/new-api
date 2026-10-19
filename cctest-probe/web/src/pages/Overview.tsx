import { ReloadOutlined, ThunderboltOutlined } from '@ant-design/icons';
import { Button, Dropdown, Spin, message } from 'antd';
import { useCallback, useEffect, useMemo, useState } from 'react';
import { Link } from 'react-router-dom';
import ScoreTooltip from '../components/ScoreTooltip';
import Sparkline from '../components/Sparkline';
import VerdictTag from '../components/VerdictTag';
import { fetchDetail, fetchOverview, triggerProbe } from '../lib/api';
import { formatAgo, formatLatency, formatScore } from '../lib/format';
import { useSession } from '../lib/session-context';
import type { Depth, RunView, TierView } from '../lib/types';
import { runTone } from '../lib/verdict';

export default function Overview() {
  const { isAdmin } = useSession();
  const [tiers, setTiers] = useState<TierView[]>([]);
  const [trends, setTrends] = useState<Record<string, RunView[]>>({});
  const [loading, setLoading] = useState(true);
  const [probing, setProbing] = useState<string | null>(null);

  const load = useCallback(async () => {
    setLoading(true);
    try {
      const { tiers } = await fetchOverview();
      setTiers(tiers);

      // 趋势需要逐组合取（后端按组合分深度返回），与主看板数据并行拉。
      // 只取浅测序列画缩略趋势：浅测频率高、点更密，且与深测分数不可混比。
      const entries = await Promise.all(
        tiers.flatMap((t) =>
          t.models.map(async (m) => {
            try {
              const d = await fetchDetail(t.id, m.model);
              return [`${t.id}|${m.model}`, d.shallow_trend] as const;
            } catch {
              return [`${t.id}|${m.model}`, []] as const;
            }
          }),
        ),
      );
      setTrends(Object.fromEntries(entries));
    } catch (e) {
      message.error(e instanceof Error ? e.message : '加载失败');
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    void load();
  }, [load]);

  const stats = useMemo(() => computeStats(tiers), [tiers]);

  const handleProbe = async (tier: string, model: string, depth: Depth) => {
    const key = `${tier}|${model}|${depth}`;
    setProbing(key);
    try {
      await triggerProbe(tier, model, depth);
      message.success('检测已完成，正在刷新');
      await load();
    } catch (e) {
      message.error(e instanceof Error ? e.message : '触发失败');
    } finally {
      setProbing(null);
    }
  };

  if (loading && tiers.length === 0) {
    return (
      <div className="ccp-page" style={{ display: 'grid', placeItems: 'center', minHeight: 300 }}>
        <Spin />
      </div>
    );
  }

  return (
    <div className="ccp-page">
      <div className="page-head">
        <h2 className="page-title">总览看板</h2>
        <span className="muted">{stats.lastCheck ? `${formatAgo(stats.lastCheck)}更新` : '暂无数据'}</span>
        <span className="spacer" />
        <Button size="small" icon={<ReloadOutlined />} onClick={() => void load()}>
          刷新
        </Button>
      </div>

      <div className="kpis">
        <Kpi
          label="官方认定率"
          value={stats.total > 0 ? `${Math.round((stats.official / stats.total) * 100)}` : '—'}
          unit={stats.total > 0 ? '%' : undefined}
          sub={`${stats.official} / ${stats.total} 组合`}
          tone={stats.total > 0 && stats.official === stats.total ? 'up' : undefined}
        />
        <Kpi
          label="平均总分"
          value={stats.avgScore === null ? '—' : stats.avgScore.toFixed(1)}
          sub="仅计入已完成的检测"
        />
        <Kpi
          label="异常组合"
          value={String(stats.abnormal)}
          sub={stats.abnormalNames.join('、') || '无'}
          tone={stats.abnormal > 0 ? 'mid' : undefined}
        />
        <Kpi label="无数据组合" value={String(stats.noData)} sub="未测到或从未检测" />
      </div>

      {tiers.map((tier) => (
        <TierCard
          key={tier.id}
          tier={tier}
          trends={trends}
          isAdmin={isAdmin}
          probing={probing}
          onProbe={handleProbe}
        />
      ))}
    </div>
  );
}

function TierCard({
  tier,
  trends,
  isAdmin,
  probing,
  onProbe,
}: {
  tier: TierView;
  trends: Record<string, RunView[]>;
  isAdmin: boolean;
  probing: string | null;
  onProbe: (tier: string, model: string, depth: Depth) => void;
}) {
  const done = tier.models.filter((m) => m.latest?.status === 'done');
  const officialCount = done.filter((m) => runTone(m.latest) === 'up').length;
  const avg =
    done.length > 0
      ? done.reduce((sum, m) => sum + (m.latest?.total_score ?? 0), 0) / done.length
      : null;

  return (
    <div className="card">
      <div className="card-head">
        <span className="tag tier">{tier.name}</span>
        <span className="card-title" style={{ fontFamily: 'var(--mono)', fontSize: 13 }}>
          {tier.id}
        </span>
        {done.length > 0 && (
          <span className={`tag ${officialCount === done.length ? 'up' : 'mid'}`}>
            {officialCount}/{done.length} 官方
          </span>
        )}
        <span className="spacer" />
        {avg !== null && <span className="muted">均分 {avg.toFixed(1)}</span>}
      </div>

      <div className="card-body flush">
        {tier.models.map((m) => (
          <ComboRow
            key={m.model}
            tierID={tier.id}
            model={m.model}
            run={m.latest}
            trend={trends[`${tier.id}|${m.model}`] ?? []}
            isAdmin={isAdmin}
            probing={probing}
            onProbe={onProbe}
          />
        ))}
      </div>
    </div>
  );
}

function ComboRow({
  tierID,
  model,
  run,
  trend,
  isAdmin,
  probing,
  onProbe,
}: {
  tierID: string;
  model: string;
  run: RunView | null;
  trend: RunView[];
  isAdmin: boolean;
  probing: string | null;
  onProbe: (tier: string, model: string, depth: Depth) => void;
}) {
  const tone = runTone(run);
  const rowClass =
    run?.status === 'failed'
      ? run.failure_class === 'abnormal' || run.failure_kind === 'target_error'
        ? 'combo-row failed'
        : 'combo-row'
      : tone === 'mid' || tone === 'down'
        ? 'combo-row abnormal'
        : 'combo-row';

  const busy = probing?.startsWith(`${tierID}|${model}|`) ?? false;

  return (
    <div className={rowClass}>
      <span className="combo-model">{model}</span>
      <VerdictTag run={run} />
      <ScoreTooltip run={run} isAdmin={isAdmin}>
        <span className={`combo-score score-${tone}`}>{formatScore(run?.total_score)}</span>
      </ScoreTooltip>
      <Sparkline runs={trend} />
      <span className="spacer" />
      {run?.latency_ms !== undefined && (
        <span className="muted">{formatLatency(run.latency_ms)}</span>
      )}
      <span className="muted">{formatAgo(run?.started_at)}</span>

      {/* 普通用户不渲染该按钮（不是置灰） */}
      {isAdmin && (
        <Dropdown
          disabled={busy}
          menu={{
            items: [
              { key: 'shallow', label: '浅测（约 $0.08 · 1 credit）' },
              { key: 'deep', label: '深测（约 $0.30 · 1 credit）' },
            ],
            onClick: ({ key }) => onProbe(tierID, model, key as Depth),
          }}
        >
          <Button size="small" icon={<ThunderboltOutlined />} loading={busy}>
            立即检测
          </Button>
        </Dropdown>
      )}

      <Link className="detail-link" to={`/detail/${tierID}/${encodeURIComponent(model)}`}>
        详情 ›
      </Link>
    </div>
  );
}

function Kpi({
  label,
  value,
  unit,
  sub,
  tone,
}: {
  label: string;
  value: string;
  unit?: string;
  sub?: string;
  tone?: 'up' | 'mid' | 'down';
}) {
  const color = tone ? `var(--st-${tone})` : undefined;
  return (
    <div className="kpi">
      <div className="kpi-label">{label}</div>
      <div className="kpi-value" style={{ color }}>
        {value}
        {unit && <span className="kpi-unit">{unit}</span>}
      </div>
      {sub && <div className="kpi-sub">{sub}</div>}
    </div>
  );
}

function computeStats(tiers: TierView[]) {
  let total = 0;
  let official = 0;
  let abnormal = 0;
  let noData = 0;
  let scoreSum = 0;
  let scoreCount = 0;
  let lastCheck = 0;
  const abnormalNames: string[] = [];

  for (const tier of tiers) {
    for (const m of tier.models) {
      const run = m.latest;
      if (!run || run.status !== 'done') {
        noData++;
        if (run?.started_at) lastCheck = Math.max(lastCheck, run.started_at);
        continue;
      }
      total++;
      lastCheck = Math.max(lastCheck, run.started_at);

      const tone = runTone(run);
      if (tone === 'up') official++;
      else {
        abnormal++;
        abnormalNames.push(`${tier.name}/${m.model}`);
      }
      if (run.total_score !== undefined) {
        scoreSum += run.total_score;
        scoreCount++;
      }
    }
  }

  return {
    total,
    official,
    abnormal,
    noData,
    abnormalNames,
    avgScore: scoreCount > 0 ? scoreSum / scoreCount : null,
    lastCheck: lastCheck || null,
  };
}
