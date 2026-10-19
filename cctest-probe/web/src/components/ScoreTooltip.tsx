import { Tooltip } from 'antd';
import type { ReactNode } from 'react';
import { Link } from 'react-router-dom';
import { formatPercent, formatRatio } from '../lib/format';
import type { RunView } from '../lib/types';
import { DEPTH_LABELS, DIMENSION_LABELS, dimensionTone, resolveVerdict } from '../lib/verdict';

/**
 * 分数气泡。内容随记录类型与角色变化：
 *
 * - 浅测：两种角色都看归因结论（预测模型 + 概率分布 + swapSuspected + reason）。
 *   浅测本来就没有 11 维与 tokenAudit，故两种角色内容相同。
 * - 深测：普通用户看判定与归因；管理员额外看扣分维度、实际倍率、缓存命中。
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
  if (!run || run.status !== 'done') return <>{children}</>;

  return (
    <Tooltip title={<TooltipBody run={run} isAdmin={isAdmin} />} placement="right">
      {children}
    </Tooltip>
  );
}

function TooltipBody({ run, isAdmin }: { run: RunView; isAdmin: boolean }) {
  const verdict = resolveVerdict(run.verdict_key);

  return (
    <div className="pop">
      <div className="pop-head">
        <span>
          {run.total_score ?? '—'} 分 · {verdict.label}
        </span>
        <span className="spacer" />
        <span style={{ opacity: 0.7, fontWeight: 400 }}>{DEPTH_LABELS[run.depth] ?? run.depth}</span>
      </div>

      {run.attribution && <AttributionBlock run={run} />}

      {/* 深测 + 管理员才有维度与倍率。未登录时后端不下发这些键。 */}
      {isAdmin && run.scores && Object.keys(run.scores).length > 1 && (
        <LowDimensions scores={run.scores} />
      )}
      {isAdmin && run.token_audit && (
        <>
          <div className="pop-row">
            <span className="k">实际倍率</span>
            <span>{formatRatio(run.token_audit.overallRatio)}</span>
          </div>
          <div className="pop-row">
            <span className="k">缓存命中</span>
            <span>{formatPercent(run.token_audit.cacheHitRate)}</span>
          </div>
        </>
      )}

      <div className="pop-reason">
        <Link to={`/detail/${run.tier_id}/${encodeURIComponent(run.model)}`}>
          查看完整详情 ›
        </Link>
      </div>
    </div>
  );
}

/** 归因结论：普通用户理解"得分怎么来的"的核心 */
function AttributionBlock({ run }: { run: RunView }) {
  const attr = run.attribution;
  if (!attr) return null;

  return (
    <>
      <div className="pop-row">
        <span className="k">指纹归因</span>
        <span style={{ fontFamily: 'var(--mono)' }}>{attr.prediction}</span>
        <span style={{ opacity: 0.7 }}>{attr.probability}%</span>
      </div>
      <div className="pop-row">
        <span className="k">家族判定</span>
        <span>
          {attr.family} {attr.familyProbability}%
        </span>
      </div>
      <div className="pop-row">
        <span className="k">是否被换</span>
        <span>{attr.swapSuspected ? '疑似被替换' : '未发现替换'}</span>
      </div>
      {attr.top.length > 1 && (
        <div className="pop-row" style={{ alignItems: 'flex-start' }}>
          <span className="k">概率分布</span>
          <span>
            {attr.top
              .filter((t) => t.probability > 0)
              .map((t) => `${t.model} ${t.probability}%`)
              .join(' · ')}
          </span>
        </div>
      )}
      {attr.reason && <div className="pop-reason">{attr.reason}</div>}
    </>
  );
}

/** 只列扣分的维度，满分的折成一行——气泡装不下 11 行 */
function LowDimensions({ scores }: { scores: Record<string, number> }) {
  const entries = Object.entries(scores);
  const low = entries.filter(([, v]) => v < 10).sort((a, b) => a[1] - b[1]);
  const full = entries.length - low.length;

  return (
    <>
      {low.map(([key, score]) => (
        <div className="pop-row" key={key}>
          <span className="k">{DIMENSION_LABELS[key] ?? key}</span>
          <span className="dim-bar" style={{ maxWidth: 70 }}>
            <b className={dimensionTone(score)} style={{ width: `${score * 10}%` }} />
          </span>
          <span>{score}/10</span>
        </div>
      ))}
      {full > 0 && (
        <div className="pop-row" style={{ opacity: 0.6 }}>
          <span className="k">其余 {full} 维</span>
          <span>满分</span>
        </div>
      )}
    </>
  );
}
