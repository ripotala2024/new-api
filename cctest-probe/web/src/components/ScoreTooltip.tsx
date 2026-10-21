import { Popover } from 'antd';
import type { ReactNode } from 'react';
import type { RunView } from '../lib/types';
import { formatFullTime, formatLatency } from '../lib/format';
import {
  DIMENSION_LABELS,
  dimensionMax,
  dimensionTone,
  failureLabel,
  FAMILY_LABELS,
  PROVIDER_LABELS,
  resolveVerdict,
} from '../lib/verdict';

/**
 * 得分明细气泡——看板卡片的完整详情出口。
 *
 * 用 Popover 而非 Tooltip：要装下判定、归因、交付渠道、全部维度明细，
 * Tooltip 的窄版式装不下，且 Tooltip 不能把鼠标移进去读。
 *
 * 气泡内**不再提供跳转**：详情在这里一次看全，不让人为了看扣分项再翻一页。
 *
 * 核心诉求是"看出问题出在哪"，所以维度全部列出而非只列扣分项：
 * 只列扣分项的话看不到总共测了多少维、哪些是稳的，扣分维度缺少参照。
 *
 * 角色差异只剩交付渠道与错因原文（后端不向未登录下发这些键）。
 * 维度明细对两种角色都给——公开页只摆一个总分而不说哪维扣分，
 * 是在要求用户无条件信任那个数字。
 */
export default function ScoreTooltip({
  run,
  isAdmin,
  children,
}: {
  run: RunView | null;
  isAdmin: boolean;
  children: ReactNode;
}) {
  if (!run) return <>{children}</>;

  return (
    <Popover
      content={<PopoverBody run={run} isAdmin={isAdmin} />}
      placement="right"
      mouseEnterDelay={0.15}
      overlayClassName="score-pop"
      trigger="hover"
    >
      {children}
    </Popover>
  );
}

function PopoverBody({ run, isAdmin }: { run: RunView; isAdmin: boolean }) {
  const verdict = resolveVerdict(run.verdict_key);
  const scores = run.scores ?? {};
  // 浅测只有 model_attribution 一维，列成"明细"没有意义
  const hasDimensions = Object.keys(scores).length > 1;
  const failed = run.status === 'failed';

  return (
    <div className="pop">
      <div className="pop-head">
        <span className={`pop-score score-${failed ? 'none' : verdict.tone}`}>
          {failed ? '—' : (run.total_score ?? '—')}
        </span>
        <span className="pop-verdict">
          <b>{failed ? (failureLabel(run) ?? '检测失败') : verdict.label}</b>
          <i>
            {formatFullTime(run.started_at)}
            {run.latency_ms !== undefined && ` · 首字 ${formatLatency(run.latency_ms)}`}
          </i>
        </span>
      </div>

      {/* 失败态也要给出详情：卡片上只写"未测到"说明不了是谁的问题 */}
      {failed && <FailureBlock run={run} isAdmin={isAdmin} />}

      {run.attribution && <AttributionBlock run={run} />}

      {/* 交付渠道仍限管理员：响应模型名与上游渠道标识是掺假物证，
          不是公开面该暴露的运营细节。 */}
      {isAdmin && !failed && <DeliveryBlock run={run} />}

      {/* 维度明细对两种角色都给：只给总分不给扣分项，等于让人无条件
          信任那个数字。 */}
      {hasDimensions && <DimensionDetail scores={scores} />}

      {/* 倍率与缓存命中不再显示：深测已关掉 check_token_usage，
          cctest 不返回 tokenAudit。历史记录里的旧数据同样不展示，
          避免看板上一半组合有、一半没有。 */}

      {/* 浅测已停用，但历史里还有浅测记录，要说明为何没有明细 */}
      {!failed && !hasDimensions && run.depth === 'shallow' && (
        <div className="pop-note">历史浅测记录只做指纹归因，无维度明细</div>
      )}
    </div>
  );
}

/**
 * 失败详情。失败分两类且含义相反：平台侧失败是我们的监控没跑成，
 * 目标站失败才是本站真有问题，混在一起会把自家服务误伤成异常。
 */
function FailureBlock({ run, isAdmin }: { run: RunView; isAdmin: boolean }) {
  return (
    <div className="pop-attr">
      <div className="pop-row">
        <span className="k">失败类型</span>
        <span className={run.failure_class === 'abnormal' ? 'warn' : ''}>
          {failureLabel(run) ?? '未测到'}
        </span>
      </div>
      {isAdmin && run.failure_kind && (
        <div className="pop-row">
          <span className="k">失败来源</span>
          <span className="mono">{run.failure_kind}</span>
        </div>
      )}
      {isAdmin && run.error_message && <div className="pop-reason">{run.error_message}</div>}
    </div>
  );
}

/** 归因结论：两种角色都可见，是"这到底是不是声称的模型"的直接答案 */
function AttributionBlock({ run }: { run: RunView }) {
  const attr = run.attribution;
  if (!attr) return null;

  const matched = attr.prediction === run.model;

  return (
    <div className="pop-attr">
      <div className="pop-row">
        <span className="k">指纹归因</span>
        <span className={`mono ${matched ? '' : 'warn'}`}>{attr.prediction}</span>
        <span className="pct">{attr.probability}%</span>
      </div>
      <div className="pop-row">
        <span className="k">家族判定</span>
        <span>{FAMILY_LABELS[attr.family] ?? attr.family}</span>
        <span className="pct">{attr.familyProbability}%</span>
      </div>
      <div className="pop-row">
        <span className="k">是否被换</span>
        <span className={attr.swapSuspected ? 'warn' : 'ok'}>
          {attr.swapSuspected ? '疑似被替换' : '未发现替换'}
        </span>
      </div>
      {attr.top.filter((t) => t.probability > 0).length > 1 && (
        <div className="pop-row">
          <span className="k">概率分布</span>
          <span className="pop-dist">
            {attr.top
              .filter((t) => t.probability > 0)
              .map((t) => (
                <i key={t.model}>
                  {t.model} <b>{t.probability}%</b>
                </i>
              ))}
          </span>
        </div>
      )}
      {/* 采样次数决定归因可信度：1 次采样的 100% 和 3 次的 100% 不等价 */}
      <div className="pop-row">
        <span className="k">归因依据</span>
        <span>
          采样 {attr.usedOutputs} 次输出 · {attr.claimedInBank ? '声称模型在指纹库内' : '声称模型不在指纹库'}
        </span>
      </div>
      {attr.reason && <div className="pop-reason">{attr.reason}</div>}
    </div>
  );
}

/**
 * 交付渠道。响应模型名与上游渠道标识是掺假的直接物证
 * （声称 opus 实际回 sonnet、或渠道标识不是 anthropic），
 * 故仅管理员可见。cctest 未必每次都返回，缺的用 — 占位而非隐藏整块，
 * 否则无法区分"没返回"和"渠道正常"。
 */
function DeliveryBlock({ run }: { run: RunView }) {
  const mismatched = run.response_model !== undefined && run.response_model !== run.model;

  return (
    <div className="pop-attr">
      <div className="pop-row">
        <span className="k">响应模型</span>
        <span className={`mono ${mismatched ? 'warn' : ''}`}>{run.response_model ?? '—'}</span>
      </div>
      <div className="pop-row">
        <span className="k">流式渠道</span>
        <span className="mono">{run.stream_channel || '—'}</span>
      </div>
      <div className="pop-row">
        <span className="k">非流渠道</span>
        <span className="mono">{run.non_stream_channel || '—'}</span>
      </div>
      <div className="pop-row">
        <span className="k">检测协议</span>
        <span>{run.provider ? (PROVIDER_LABELS[run.provider] ?? run.provider) : '—'}</span>
      </div>
    </div>
  );
}

/**
 * 维度明细，全部列出并按得分率升序——扣分的排在最上面，
 * 一眼就能看到问题出在哪，不用在满分项里找。
 */
function DimensionDetail({ scores }: { scores: Record<string, number> }) {
  // 按得分率排序而非绝对分：behavior_probes 的 24/25 比 model_attribution
  // 的 10/10 分数高，但前者才是扣了分的那一维。
  const rows = Object.entries(scores)
    .map(([key, score]) => ({ key, score, max: dimensionMax(key) }))
    .sort((a, b) => a.score / a.max - b.score / b.max || a.key.localeCompare(b.key));
  const lost = rows.filter((r) => r.score < r.max).length;

  return (
    <div className="pop-dims">
      <div className="pop-dims-head">
        <span>得分明细</span>
        <span className="spacer" />
        {lost > 0 ? (
          <span className="warn">{lost} 维扣分</span>
        ) : (
          <span className="ok">全维满分</span>
        )}
      </div>
      {rows.map(({ key, score, max }) => (
        <div
          className={`pop-dim ${score === 0 ? 'zero' : score < max ? 'partial' : ''}`}
          key={key}
        >
          <span className="pop-dim-name">{DIMENSION_LABELS[key] ?? key}</span>
          <span className="pop-dim-bar">
            {/* 按满分归一，否则 behavior_probes 的 24 分会画成 240% */}
            <b
              className={dimensionTone(score, max)}
              style={{ width: `${(score / max) * 100}%` }}
            />
          </span>
          {/* 非 10 分制的维度标出分母，不然 15 分看着像超了满分 */}
          <span className="pop-dim-val">{max === 10 ? score : `${score}/${max}`}</span>
        </div>
      ))}
    </div>
  );
}
