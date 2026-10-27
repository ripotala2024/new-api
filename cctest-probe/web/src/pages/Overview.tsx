import { LoadingOutlined, ReloadOutlined, ThunderboltOutlined } from '@ant-design/icons';
import { Button, Popconfirm, Spin, Tabs, Tag, message } from 'antd';
import { useTranslation } from 'react-i18next';
import { testingI18n } from '../lib/testing-i18n';
import { useCallback, useEffect, useState } from 'react';
import { Link } from 'react-router-dom';
import ScoreTooltip from '../components/ScoreTooltip';
import Sparkline from '../components/Sparkline';
import VerdictTag from '../components/VerdictTag';
import { ApiError, fetchDetail, fetchOverview, triggerProbe, triggerProbeAll } from '../lib/api';
import { formatAgo, formatScore } from '../lib/format';
import { useSession } from '../lib/session-context';
import type { ComboModel, RunView, TierView } from '../lib/types';
import { runTone } from '../lib/verdict';

export default function Overview() {
  const { isAdmin, embedded } = useSession();
  const [selectedParent, setSelectedParent] = useState('');
  const [selectedGroup, setSelectedGroup] = useState('');
  const [tiers, setTiers] = useState<TierView[]>([]);
  const [trends, setTrends] = useState<Record<string, RunView[]>>({});
  const [loading, setLoading] = useState(true);
  const [probing, setProbing] = useState<string | null>(null);
  const [probingAll, setProbingAll] = useState(false);
  const [lastCheck, setLastCheck] = useState(0);

  // silent 用于后台自刷：失败时不弹 toast。iframe 里冒出一条红色报错
  // 很突兀，而下一轮 5 分钟后会再试，上一轮的数据仍在显示。
  const load = useCallback(async (silent = false) => {
    setLoading(true);
    try {
      const { tiers } = await fetchOverview();
      setTiers(tiers);
      setLastCheck(
        Math.max(0, ...tiers.flatMap((t) => t.models.map((m) => m.latest?.started_at ?? 0))),
      );
    } catch (e) {
      if (!silent) {
        message.error(e instanceof Error ? e.message : '加载失败');
      }
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    void load();
  }, [load]);

  // 嵌入页定时自刷：iframe 常年挂在宿主页上没人手动刷，不自刷就会一直
  // 显示打开那一刻的数据。5 分钟足够——检测本身最密也是每 2 小时一轮。
  // 非嵌入模式不开：那里有刷新按钮，而后台轮询会打断正在看的页面。
  useEffect(() => {
    if (!embedded) return;
    const timer = setInterval(() => void load(true), 5 * 60 * 1000);
    return () => clearInterval(timer);
  }, [embedded, load]);

  const handleProbe = async (tier: string, model: string) => {
    const key = `${tier}|${model}`;
    setProbing(key);
    try {
      await triggerProbe(tier, model);
      message.success('深测完成，正在刷新');
      await load();
    } catch (e) {
      message.error(e instanceof Error ? e.message : '触发失败');
    } finally {
      setProbing(null);
    }
  };

  // 后端按并发上限执行所有可检测的分组模型，完成后返回整轮结果。
  const handleProbeAll = async () => {
    setProbingAll(true);
    try {
      const res = await triggerProbeAll();
      const failed = res.results.filter((r) => !r.ok);
      if (failed.length === 0) {
        message.success(`${res.total} 个组合全部检测完成`);
      } else {
        // 逐条列出失败组合：全量深测花的是真 credit，哪个没测成必须说清楚
        message.warning(
          `${res.ok}/${res.total} 成功，失败：${failed.map((r) => `${r.tier_id}/${r.model}`).join('、')}`,
          6,
        );
      }
      await load();
      setProbingAll(false);
    } catch (e) {
      if (e instanceof ApiError && e.status === 409) {
        message.warning(e.message, 6);
        setProbingAll(false);
        return;
      }
      message.error(e instanceof Error ? e.message : '一键检测失败');
      setProbingAll(false);
    }
  };

  const parents = Array.from(
    new Map(
      tiers.map((scope) => [
        scope.parent_tier_id ?? scope.id,
        scope.parent_tier_name ?? scope.name,
      ]),
    ),
  );
  const parentID = parents.some(([id]) => id === selectedParent) ? selectedParent : parents[0]?.[0];
  const groups = tiers.filter((scope) => (scope.parent_tier_id ?? scope.id) === parentID);
  const activeGroup = groups.find((scope) => scope.id === selectedGroup) ?? groups[0];
  const visibleScopes = tiers.some((scope) => scope.parent_tier_id)
    ? activeGroup
      ? [activeGroup]
      : []
    : tiers;
  const comboCount = tiers.reduce(
    (n, scope) => n + scope.models.filter((model) => !model.skip_reason).length,
    0,
  );

  useEffect(() => {
    if (!isAdmin || !activeGroup) return;
    let active = true;
    const scopes = tiers.some((scope) => scope.parent_tier_id) ? [activeGroup] : tiers;
    void Promise.all(
      scopes.flatMap((scope) =>
        scope.models
          .filter((m) => !m.skip_reason)
          .map(async (m) => {
            const key = `${scope.id}|${m.model}`;
            try {
              return [key, (await fetchDetail(scope.id, m.model)).deep_trend] as const;
            } catch {
              return [key, [] as RunView[]] as const;
            }
          }),
      ),
    ).then((entries) => {
      if (active) setTrends(Object.fromEntries(entries));
    });
    return () => {
      active = false;
    };
  }, [activeGroup, isAdmin, tiers]);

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
        <h2 className="page-title">模型质量监控</h2>
        <span className="muted">{lastCheck ? `${formatAgo(lastCheck)}更新` : '暂无数据'}</span>
        <span className="spacer" />
        {isAdmin && !embedded && (
          // disabled 必须加在 Popconfirm 上而非只靠 Button 的 loading：
          // loading 只吞掉 Button 自身的 onClick，Popconfirm 的弹窗触发
          // 仍会响应点击，确认框一弹就能发起第二轮。
          <Popconfirm
            title={`一键深测 ${comboCount} 个组合`}
            description={`并发执行，约消耗 ${comboCount} credit，需等全部跑完。`}
            okText="开始"
            cancelText="取消"
            disabled={probingAll || probing !== null || comboCount === 0}
            onConfirm={() => void handleProbeAll()}
          >
            <Button
              size="small"
              type="primary"
              icon={<ReloadOutlined />}
              loading={probingAll}
              disabled={probing !== null || comboCount === 0}
            >
              {probingAll ? `检测中（${comboCount} 个组合）` : '刷新'}
            </Button>
          </Popconfirm>
        )}
      </div>

      {tiers.some((scope) => scope.parent_tier_id) && (
        <>
          <Tabs
            activeKey={parentID}
            onChange={(id) => {
              setSelectedParent(id);
              setSelectedGroup('');
            }}
            items={parents.map(([key, label]) => ({ key, label }))}
          />
          <Tabs
            activeKey={activeGroup?.id}
            onChange={setSelectedGroup}
            items={groups.map((scope) => ({ key: scope.id, label: scope.name }))}
          />
        </>
      )}
      {visibleScopes.map((tier) => (
        <section className="tier-section" key={tier.id}>
          <div className="tier-head">
            <span className="tag tier">{tier.name}</span>
            <span className="tier-id">{tier.id}</span>
          </div>

          {/* 每档一个卡片网格：四个模型宽屏一行铺开，窄屏自动折行 */}
          <div className="model-grid">
            {tier.models.map((m) => (
              <ModelCard
                key={m.model}
                tierID={tier.id}
                view={m}
                trend={trends[`${tier.id}|${m.model}`] ?? []}
                isAdmin={isAdmin}
                busy={!m.skip_reason && (probing === `${tier.id}|${m.model}` || probingAll)}
                locked={probing !== null || probingAll}
                inBatch={probingAll}
                onProbe={handleProbe}
              />
            ))}
          </div>
        </section>
      ))}
    </div>
  );
}

/**
 * 模型卡片。信息层级自上而下：
 *   模型名 → 大号总分 + 判定标签 → 上次检测时间 → 趋势条
 *
 * 分数做成主体，因为它是唯一能横向比较的量；判定标签负责给分数定性
 * （73 分可能是"官方·有瑕疵"，也可能是"归因存疑"）。
 * 维度明细与归因挂在分数的 hover 气泡里，不占卡片版面。
 */
function ModelCard({
  tierID,
  view,
  trend,
  isAdmin,
  busy,
  locked,
  inBatch,
  onProbe,
}: {
  tierID: string;
  view: ComboModel;
  trend: RunView[];
  isAdmin: boolean;
  busy: boolean;
  locked: boolean;
  /** 整轮一键深测进行中。每张卡都要显示，因为 8 个组合是并发跑的 */
  inBatch: boolean;
  onProbe: (tier: string, model: string) => void;
}) {
  const { t } = useTranslation(undefined, { i18n: testingI18n });
  const run = view.latest;
  const model = view.model;
  const tone = runTone(run);

  // 左侧色条的四态。异常与"未测到"必须能一眼区分：
  // 前者是目标站真的有问题，后者只是我们没拿到数据，不该一起标红。
  const state = (() => {
    if (view.skip_reason || !run) return 'void';
    if (run.status === 'failed') {
      return run.failure_class === 'abnormal' ? 'bad' : 'void';
    }
    if (run.status !== 'done') return 'void';
    if (tone === 'up') return 'good';
    if (tone === 'mid') return 'warn';
    return 'bad';
  })();

  return (
    <div className={`mcard ${state}${busy ? ' probing' : ''}`}>
      <div className="mcard-top">
        {/* 详情页含检测历史与原始报文入口，仅管理员可进。
            公开页渲染成纯文本而非置灰链接：置灰会引出"为什么点不了"，
            也暴露了路由的存在。 */}
        {isAdmin ? (
          <Link className="mcard-model" to={`/detail/${tierID}/${encodeURIComponent(model)}`}>
            {model}
          </Link>
        ) : (
          <span className="mcard-model static">{model}</span>
        )}
        {isAdmin && (
          <Button
            className="mcard-probe"
            size="small"
            type="text"
            icon={<ThunderboltOutlined />}
            loading={busy}
            disabled={!!view.skip_reason || (locked && !busy)}
            onClick={() => onProbe(tierID, model)}
            title="立即深测"
          />
        )}
      </div>

      <ScoreTooltip run={run} isAdmin={isAdmin}>
        <div className="mcard-score-wrap">
          <span className={`mcard-score score-${tone}`}>
            {view.skip_reason ? '—' : formatScore(run?.total_score)}
          </span>
          <>{view.skip_reason ? <Tag>{t('quality_unsupported')}</Tag> : <VerdictTag run={run} />}</>
        </div>
      </ScoreTooltip>

      {/* 检测进行中时盖掉时间戳：此刻"12 分钟前检测"指的是上一轮的旧结果，
          与卡上同时转着的 loading 并排会让人以为新结果已经出来了。 */}
      <div className="mcard-meta">
        {busy ? (
          <span className="mcard-running">
            <LoadingOutlined spin />
            {inBatch ? '正在进行新一轮检测' : '正在检测'}
          </span>
        ) : (
          <span>{run?.started_at ? `${formatAgo(run.started_at)}检测` : '从未检测'}</span>
        )}
      </div>

      {/* 趋势条贴卡片底部，与分数共享同一张卡的视觉范围 */}
      <div className="mcard-trend">
        {trend.length > 1 ? (
          <>
            <Sparkline runs={trend} />
            <span className="mcard-trend-note">近 {trend.length} 次深测</span>
          </>
        ) : (
          <span className="mcard-trend-note dim">趋势需至少两次检测</span>
        )}
      </div>
    </div>
  );
}
