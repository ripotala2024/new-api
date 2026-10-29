import { Button, Popover, Spin } from 'antd';
import { useEffect, useId, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { fetchQualityTrend } from '../lib/api';
import { formatFullTime, formatTime } from '../lib/format';
import { testingI18n } from '../lib/testing-i18n';
import type { QualityTrendResponse, RunView } from '../lib/types';
import { runTone } from '../lib/verdict';
import ScoreDetails from './ScoreDetails';

/** 最近七次检测以折线直接展示在卡片底部，详情只由点击触发。 */
export default function QualityTrendLine({ tierID, model, run, isAdmin }: {
  tierID: string;
  model: string;
  run: RunView | null;
  isAdmin: boolean;
}) {
  const gradientID = useId();
  const [selectedID, setSelectedID] = useState<number | null>(null);
  const { t } = useTranslation(undefined, { i18n: testingI18n });
  const [result, setResult] = useState<{ key: string; data: QualityTrendResponse } | null>(null);
  const [error, setError] = useState(false);
  const [retry, setRetry] = useState(0);
  const key = `${tierID}|${model}|${isAdmin}|${run?.id ?? 0}|${run?.status}|${run?.finished_at}|${retry}`;
  const data = result?.key === key ? result.data : null;

  useEffect(() => {
    const controller = new AbortController();
    setError(false);
    fetchQualityTrend(tierID, model, controller.signal)
      .then((response) => {
        if (!controller.signal.aborted) setResult({ key, data: response });
      })
      .catch(() => {
        if (!controller.signal.aborted) setError(true);
      });
    return () => controller.abort();
  }, [key, tierID, model]);

  if (!data) return (
    <div className="mcard-trend">
      {error ? <Button type="link" size="small" onClick={() => setRetry(retry + 1)}>{t('Retry trend')}</Button> : <Spin size="small" />}
    </div>
  );
  if (data.runs.length === 0) return null;

  const left = 26, right = 286, top = 12, bottom = 80, chartHeight = 100;
  const points = data.runs.map((point, index) => ({
    run: point,
    hasScore: point.status === 'done' && point.total_score !== undefined,
    x: data.runs.length === 1 ? right : left + (index / (data.runs.length - 1)) * (right - left),
    y: point.status === 'done' && point.total_score !== undefined
      ? bottom - (Math.min(100, Math.max(0, point.total_score)) / 100) * (bottom - top)
      : bottom + 8,
  }));
  const segments: Array<typeof points> = [];
  for (let index = 0; index < points.length; index++) {
    const point = points[index];
    if (!point.hasScore) continue;
    if (index > 0 && points[index - 1].hasScore) segments[segments.length - 1].push(point);
    else segments.push([point]);
  }
  const line = segments.map((segment) => segment.map((point, index) => `${index ? 'L' : 'M'}${point.x},${point.y}`).join(' ')).join(' ');
  const area = segments.map((segment) => `M${segment[0].x},${bottom} ${segment.map((point) => `L${point.x},${point.y}`).join(' ')} L${segment[segment.length - 1].x},${bottom} Z`).join(' ');

  return (
    <div className="mcard-trend quality-line-section">
      <div className="quality-line-chart" role="group" aria-label={t('Latest seven checks')}>
        <svg viewBox={`0 0 300 ${chartHeight}`} aria-hidden="true">
          <defs>
            <linearGradient id={gradientID} x1="0" y1="0" x2="0" y2="1">
              <stop offset="0%" stopColor="var(--st-up)" stopOpacity="0.16" />
              <stop offset="100%" stopColor="var(--st-up)" stopOpacity="0.01" />
            </linearGradient>
          </defs>
          {[0, 50, 100].map((score) => {
            const y = bottom - (score / 100) * (bottom - top);
            return <g key={score}><line className="quality-line-grid" x1={left} x2={right} y1={y} y2={y} /></g>;
          })}
          <line className="quality-line-axis" x1={left} x2={left} y1={top} y2={bottom} />
          <line className="quality-line-axis" x1={left} x2={right} y1={bottom} y2={bottom} />
          <path d={area} fill={`url(#${gradientID})`} />
          <path d={line} className="quality-line-path" />
          {points.map((point, index) => (
            <g key={point.run.id}>
              {index === points.length - 1 && <circle cx={point.x} cy={point.y} r={7} className={`quality-line-halo score-${runTone(point.run)}`} />}
              <circle cx={point.x} cy={point.y} r={selectedID === point.run.id ? 4.5 : 3.3} className={`quality-line-dot score-${runTone(point.run)}`} />
            </g>
          ))}
        </svg>
        <div className="quality-line-ticks" aria-hidden="true">
          {[0, 50, 100].map((score) => <span key={score} style={{ top: `${(bottom - (score / 100) * (bottom - top)) / chartHeight * 100}%` }}>{score}</span>)}
        </div>
        <div className="quality-line-dates" aria-hidden="true">
          <span>{points.length > 1 ? formatTime(points[0].run.started_at) : ''}</span>
          <span>{formatTime(points[points.length - 1].run.started_at)}</span>
        </div>
        {points.map((point) => (
          <Popover key={point.run.id} trigger="click" placement="right" overlayClassName="score-pop"
            open={selectedID === point.run.id}
            onOpenChange={(open) => setSelectedID((current) => open ? point.run.id : current === point.run.id ? null : current)}
            content={<ScoreDetails run={point.run} isAdmin={isAdmin} />}>
            <button type="button" className="quality-line-hit"
              style={{ left: `${point.x / 3}%`, top: `${point.y / chartHeight * 100}%` }}
              aria-label={t('Trend point', { time: formatFullTime(point.run.started_at), score: point.hasScore ? point.run.total_score : t('Check failed') })} />
          </Popover>
        ))}
      </div>
    </div>
  );
}
