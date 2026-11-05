import {
  LoadingOutlined,
  PictureOutlined,
  ReloadOutlined,
  ThunderboltOutlined,
} from '@ant-design/icons';
import { Button, Popconfirm, Spin, Tabs, Tag, message } from 'antd';
import { useTranslation } from 'react-i18next';
import { testingI18n } from '../lib/testing-i18n';
import { useCallback, useEffect, useRef, useState } from 'react';
import { Link } from 'react-router-dom';
import ManualTestForm from '../components/ManualTestForm';
import ManualTestModal from '../components/ManualTestModal';
import QualityTrendLine from '../components/QualityTrendLine';
import VerdictTag from '../components/VerdictTag';
import {
  ApiError,
  fetchBatchStatus,
  fetchOverview,
  triggerProbe,
  triggerProbeAll,
} from '../lib/api';
import { formatFullTime, formatScore } from '../lib/format';
import { useSession } from '../lib/session-context';
import type { ComboModel, QualityBatch, TierView } from '../lib/types';
import { runTone } from '../lib/verdict';

export default function Overview() {
  const { isAdmin, embedded, loading: sessionLoading } = useSession();
  const [messageApi, messageHolder] = message.useMessage();
  const { t } = useTranslation(undefined, { i18n: testingI18n });
  const [selectedParent, setSelectedParent] = useState('');
  const [selectedGroup, setSelectedGroup] = useState('');
  const [catalog, setCatalog] = useState<{ isAdmin: boolean; tiers: TierView[] } | null>(null);
  const tiers = !sessionLoading && catalog?.isAdmin === isAdmin ? catalog.tiers : [];
  const [loading, setLoading] = useState(true);
  const [probing, setProbing] = useState<string | null>(null);
  const [submittingBatch, setSubmittingBatch] = useState(false);
  const [batch, setBatch] = useState<QualityBatch | null>(null);
  // 正在编辑人工实测的组合。null 表示表单关着。
  // 提到页面级而非卡片级：一次只该有一个表单开着，而卡片各自持有状态
  // 就要靠额外协调才能保证这件事。
  const [editingManual, setEditingManual] = useState<{ tier: string; model: string } | null>(null);
  const lastBatch = useRef<QualityBatch | null>(null);
  const probingAll = batch?.running ?? false;

  // silent 用于后台自刷：失败时不弹 toast。iframe 里冒出一条红色报错
  // 很突兀，而下一轮 5 分钟后会再试，上一轮的数据仍在显示。
  const load = useCallback(
    async (silent = false, signal?: AbortSignal) => {
      setLoading(true);
      try {
        const { tiers } = await fetchOverview(signal);
        if (!signal?.aborted) setCatalog({ isAdmin, tiers });
      } catch (e) {
        if (!silent && !signal?.aborted) {
          messageApi.error(e instanceof Error ? e.message : '加载失败');
        }
      } finally {
        if (!signal?.aborted) setLoading(false);
      }
    },
    [messageApi, isAdmin],
  );

  useEffect(() => {
    if (sessionLoading) return;
    const controller = new AbortController();
    void load(false, controller.signal);
    return () => controller.abort();
  }, [load, sessionLoading]);

  // Keep status independent of the initiating request, including after a reload.
  useEffect(() => {
    if (!isAdmin) {
      setBatch(null);
      lastBatch.current = null;
      return;
    }
    let stopped = false;
    let timer: ReturnType<typeof setTimeout>;
    const poll = async () => {
      try {
        const current = await fetchBatchStatus();
        if (stopped) return;
        const previous = lastBatch.current;
        lastBatch.current = current;
        setBatch(current);
        if (current.running || previous?.running) await load(true);
        if (
          previous?.running &&
          previous.id > 0 &&
          !current.running &&
          previous.id === current.id
        ) {
          messageApi.info(
            t('Batch finished', {
              completed: current.completed,
              total: current.total,
              failed: current.failed,
            }),
          );
        }
      } catch {
        /* A temporary disconnect does not stop background work. */
      } finally {
        if (!stopped) timer = setTimeout(poll, 3000);
      }
    };
    void poll();
    return () => {
      stopped = true;
      clearTimeout(timer);
    };
  }, [isAdmin, load, t, messageApi]);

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
      messageApi.success('深测完成，正在刷新');
      await load();
    } catch (e) {
      messageApi.error(e instanceof Error ? e.message : '触发失败');
    } finally {
      setProbing(null);
    }
  };

  // scope 为空才是全站；分组模式下只测当前 Tab。
  const handleProbeAll = async (scope: string) => {
    setSubmittingBatch(true);
    try {
      const current = await triggerProbeAll(scope);
      lastBatch.current = current;
      setBatch(current);
      messageApi.success(t('Batch started'));
    } catch (e) {
      if (e instanceof ApiError && e.status === 409) {
        messageApi.info(t('Batch already running'));
        try {
          const current = await fetchBatchStatus();
          lastBatch.current = current;
          setBatch(current);
        } catch {
          /* retry by polling */
        }
      } else {
        messageApi.error(e instanceof Error ? e.message : '一键检测失败');
      }
    } finally {
      setSubmittingBatch(false);
    }
  };

  const batchJobs = new Map(
    (batch?.jobs ?? []).map((job) => [`${job.tier_id}|${job.model}`, job.state]),
  );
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
  const groupMode = tiers.some((scope) => scope.parent_tier_id);
  const visibleScopes = groupMode ? (activeGroup ? [activeGroup] : []) : tiers;
  // 批量检测只覆盖当前 Tab。一轮全量是几十次付费检测，而运维点按钮时
  // 关心的是眼前这一组；组合数与 credit 预估也必须跟实际要测的范围一致。
  const batchScope = groupMode ? (activeGroup?.id ?? '') : '';
  const comboCount = visibleScopes.reduce(
    (n, scope) => n + scope.models.filter((model) => !model.skip_reason).length,
    0,
  );


  if ((loading || sessionLoading) && tiers.length === 0) {
    return (
      <div className="ccp-page" style={{ display: 'grid', placeItems: 'center', minHeight: 300 }}>
        {messageHolder}
        <Spin />
      </div>
    );
  }

  return (
    <div className="ccp-page">
      {messageHolder}
      <div className="page-head">
        <h2 className="page-title">模型质量监控</h2>
        <span className="muted">{t('We pay cctest to assess model quality')}</span>
        <a href="https://cctest.ai/" target="_blank" rel="noopener noreferrer">
          {t('Visit cctest to test model quality')} <span aria-hidden="true">↗</span>
        </a>
        <span className="spacer" />
        {/* 只重新拉数据，不发起检测。这个位置原先只有一个写着"刷新"的
            批量检测按钮，想看最新结果就得先付一轮 credit，故拆成两个。
            嵌入页自带 5 分钟轮询，不需要它。 */}
        {isAdmin && !embedded && (
          <Button
            size="small"
            type="text"
            icon={<ReloadOutlined />}
            loading={loading}
            onClick={() => void load()}
          >
            刷新
          </Button>
        )}
        {isAdmin &&
          !embedded &&
          (probingAll ? (
            <Button
              size="small"
              type="primary"
              icon={<ThunderboltOutlined />}
              onClick={() => messageApi.info(t('Batch already running'))}
            >
              {t('Background checking')}
            </Button>
          ) : (
            <Popconfirm
              title={`批量深测${batchScope ? `「${activeGroup?.name}」` : ''} ${comboCount} 个模型`}
              description={t('Background batch help', { count: comboCount })}
              okText="开始"
              cancelText="取消"
              disabled={submittingBatch || probing !== null || comboCount === 0}
              onConfirm={() => void handleProbeAll(batchScope)}
            >
              <Button
                size="small"
                type="primary"
                icon={<ThunderboltOutlined />}
                loading={submittingBatch}
                disabled={submittingBatch || probing !== null || comboCount === 0}
              >
                批量检测（{comboCount}）
              </Button>
            </Popconfirm>
          ))}
      </div>

      {isAdmin && batch?.running && (
        <div className="muted" role="status" style={{ marginBottom: 16 }}>
          {batch.recovering
            ? t('Recovering checks')
            : t('Batch progress', {
                completed: batch.completed,
                total: batch.total,
                active: batch.active,
                queued: batch.queued,
              })}
        </div>
      )}
      {groupMode && (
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
          {!groupMode && (
            <div className="tier-head">
              <span className="tag tier">{tier.name}</span>
            </div>
          )}

          {/* 每档一个卡片网格：四个模型宽屏一行铺开，窄屏自动折行 */}
          <div className="model-grid">
            {tier.models.map((m) => (
              <ModelCard
                key={m.model}
                tierID={tier.id}
                view={m}
                unsupportedMessage={
                  tier.name === '1-Claude专属1-AWS直连' ? 'Bedrock quality unsupported' : undefined
                }
                isAdmin={isAdmin}
                busy={
                  !m.skip_reason &&
                  (probing === `${tier.id}|${m.model}` ||
                    (probingAll && batchJobs.get(`${tier.id}|${m.model}`) === 'running'))
                }
                queued={probingAll && batchJobs.get(`${tier.id}|${m.model}`) === 'queued'}
                locked={probing !== null || probingAll}
                inBatch={probingAll && (batch?.id ?? 0) > 0}
                onProbe={handleProbe}
                onEditManual={
                  isAdmin
                    ? (tier, model) => setEditingManual({ tier, model })
                    : undefined
                }
              />
            ))}
          </div>
        </section>
      ))}

      {/* 表单挂在页面级：卡片只负责发起，不持有表单状态。 */}
      {editingManual && (
        <ManualTestForm
          tierID={editingManual.tier}
          model={editingManual.model}
          current={manualTestOf(tiers, editingManual.tier, editingManual.model)}
          open
          onClose={() => setEditingManual(null)}
          // 必须重新拉数据而不是改本地 state：image_url 的 v 参数由服务端
          // 按新 updated_at 生成，本地拼不出来，拼错就会继续显示旧图的缓存。
          onSaved={() => void load()}
        />
      )}
    </div>
  );
}

/** 从已加载的看板数据里取某组合当前的人工实测结果。 */
function manualTestOf(tiers: TierView[], tier: string, model: string) {
  return tiers
    .find((t) => t.id === tier)
    ?.models.find((m) => m.model === model)?.manual_test;
}

/**
 * 模型卡片。信息层级自上而下：
 *   模型名 → 大号总分 + 判定标签 → 上次检测时间 → 趋势条
 *
 * 分数做成主体，因为它是唯一能横向比较的量；判定标签负责给分数定性
 * （73 分可能是"官方·有瑕疵"，也可能是"归因存疑"）。
 * 趋势条直接展示，点击检测记录查看该次维度明细。
 */
function ModelCard({
  tierID,
  view,
  unsupportedMessage,
  isAdmin,
  busy,
  locked,
  inBatch,
  queued,
  onProbe,
  onEditManual,
}: {
  tierID: string;
  view: ComboModel;
  unsupportedMessage?: string;
  isAdmin: boolean;
  busy: boolean;
  locked: boolean;
  /** 整轮一键深测进行中。每张卡都要显示，因为 8 个组合是并发跑的 */
  inBatch: boolean;
  queued: boolean;
  onProbe: (tier: string, model: string) => void;
  /** 管理员才传。打开上传/编辑表单。 */
  onEditManual?: (tier: string, model: string) => void;
}) {
  const { t } = useTranslation(undefined, { i18n: testingI18n });
  const [manualOpen, setManualOpen] = useState(false);
  const run = view.latest;
  const model = view.model;
  const tone = runTone(run);
  const manual = view.manual_test;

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
        {/* 上传入口恒在（与查看按钮不同，后者只在已配置时出现）。
            刻意不受 skip_reason 约束：机器测不了的模型恰恰最需要人工实测。 */}
        {isAdmin && onEditManual && (
          <Button
            className="mcard-probe"
            size="small"
            type="text"
            icon={<PictureOutlined />}
            onClick={() => onEditManual(tierID, model)}
            title={manual ? '编辑人工实测结果' : '上传人工实测结果'}
          />
        )}
      </div>

      {/* 不支持检测的模型不给气泡：历史里可能还留着启用期的记录，但它描述的
          已经不是当前状态，摆出来等于让人按一份作废的分数判断线路。
          卡面只留"暂不支持质量检测"一个结论，hover 不响应。 */}
      <div className="mcard-score-wrap">
        <span className={`mcard-score score-${tone}`}>
          {view.skip_reason ? '—' : formatScore(run?.total_score)}
        </span>
        {view.skip_reason ? (
          <Tag style={{ whiteSpace: 'normal', minWidth: 0 }}>
            {t(unsupportedMessage ?? 'quality_unsupported')}
          </Tag>
        ) : (
          <VerdictTag run={run} />
        )}
        {/* 人工实测入口。只在该组合配过时出现——没配过的卡与改动前
            逐像素一致，这是硬要求（卡片是等高网格，多一块会撑高同行其他卡）。 */}
        {manual && (
          <button
            type="button"
            className="mcard-manual-btn"
            onClick={() => setManualOpen(true)}
            title={
              manual.public_visible === false
                ? t('Manual test not public help')
                : undefined
            }
          >
            {t('Manual test')}
            {/* 管理员要能在看板上一眼看出哪些配了但没开，不必逐个点开。 */}
            {manual.public_visible === false && <span className="manual-dot" />}
          </button>
        )}
      </div>

      {manual && (
        <ManualTestModal
          model={model}
          view={manual}
          open={manualOpen}
          onClose={() => setManualOpen(false)}
          onEdit={
            onEditManual
              ? () => {
                  setManualOpen(false);
                  onEditManual(tierID, model);
                }
              : undefined
          }
        />
      )}

      {/* 检测进行中时盖掉时间戳：此刻"12 分钟前检测"指的是上一轮的旧结果，
          与卡上同时转着的 loading 并排会让人以为新结果已经出来了。 */}
      <div className="mcard-meta">
        {queued ? (
          <span>{t('Queued for checking')}</span>
        ) : busy ? (
          <span className="mcard-running">
            <LoadingOutlined spin />
            {inBatch ? '正在进行新一轮检测' : '正在检测'}
          </span>
        ) : (
          <span>{run?.started_at ? t('Latest check time', { time: formatFullTime(run.started_at) }) : t('Never checked')}</span>
        )}
      </div>

      {(isAdmin || !view.skip_reason) && <QualityTrendLine tierID={tierID} model={model} run={run} isAdmin={isAdmin} />}
    </div>
  );
}
