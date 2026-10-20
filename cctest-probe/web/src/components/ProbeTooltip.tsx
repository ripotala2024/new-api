import { Popover, Spin } from 'antd';
import { type ReactNode, useCallback, useState } from 'react';
import { fetchProbes } from '../lib/api';
import {
  AVAIL_STATE_HINTS,
  AVAIL_STATE_LABELS,
  availDisplayState,
  formatUptime,
  probeOutcomeLabel,
  probeSourceLabel,
  probeTone,
} from '../lib/availability';
import { formatAgo, formatFullTime, formatLatency } from '../lib/format';
import type { AvailModel, ProbeView } from '../lib/types';

/**
 * 可用性详情气泡——卡片的完整详情出口。
 *
 * 用 Popover 而非 Tooltip：要装下状态说明、可用率、连败计数与近期探针
 * 列表，Tooltip 的窄版式装不下，且 Tooltip 不能把鼠标移进去读。
 *
 * 气泡内**不提供跳转**：用户明确要求详情在这里一次看全，不另开详情页。
 * 可用性看板的使用场景是"扫一眼有没有红的"，详情页会把它变成需要来回点
 * 的页面。
 *
 * 近期探针序列按需加载（hover 时才拉）：看板上十几张卡，开页就全部预取
 * 等于十几个请求，而其中大多数永远不会被看。
 */
export default function ProbeTooltip({
  tierID,
  groupID,
  view,
  failThreshold,
  isAdmin,
  children,
}: {
  tierID: string;
  groupID: string;
  view: AvailModel;
  failThreshold: number;
  isAdmin: boolean;
  children: ReactNode;
}) {
  const [probes, setProbes] = useState<ProbeView[] | null>(null);
  const [loading, setLoading] = useState(false);

  const load = useCallback(
    (open: boolean) => {
      if (!open || probes !== null || loading) return;
      setLoading(true);
      fetchProbes(tierID, groupID, view.model)
        .then((r) => setProbes(r.probes))
        // 拉不到序列不该让气泡空着：头部的状态与可用率仍然有效，
        // 故退化成空列表而非报错。
        .catch(() => setProbes([]))
        .finally(() => setLoading(false));
    },
    // groupID 必须进依赖：同名模型在多个分组里都存在，漏掉它会让两个
    // 分组的卡片共用同一份已缓存的探针序列。
    [tierID, groupID, view.model, probes, loading],
  );

  return (
    <Popover
      content={
        <PopBody
          view={view}
          failThreshold={failThreshold}
          isAdmin={isAdmin}
          probes={probes}
          loading={loading}
        />
      }
      placement="right"
      mouseEnterDelay={0.15}
      overlayClassName="score-pop"
      trigger="hover"
      onOpenChange={load}
    >
      {children}
    </Popover>
  );
}

function PopBody({
  view,
  failThreshold,
  isAdmin,
  probes,
  loading,
}: {
  view: AvailModel;
  failThreshold: number;
  isAdmin: boolean;
  probes: ProbeView[] | null;
  loading: boolean;
}) {
  const state = availDisplayState(view, failThreshold);

  return (
    <div className="pop">
      <div className="pop-head">
        <span className={`pop-score score-${view.latest ? probeTone(view.latest) : 'none'}`}>
          {formatUptime(view.uptime_percent)}
        </span>
        <span className="pop-verdict">
          <b>{AVAIL_STATE_LABELS[state]}</b>
          <i>{AVAIL_STATE_HINTS[state]}</i>
        </span>
      </div>

      <div className="pop-attr">
        <div className="pop-row">
          <span className="k">样本</span>
          <span>
            {view.sample_count > 0 ? `近 24 小时 ${view.sample_count} 次` : '窗口内无有效样本'}
          </span>
        </div>
        {/* 探针侧失败单独列出：这个数字高说明我们自己的监控有问题，
            而不是目标站有问题。不列出来的话，可用率的分母少了却没有解释。 */}
        {view.probe_side_count > 0 && (
          <div className="pop-row">
            <span className="k">探针侧失败</span>
            <span className="warn">{view.probe_side_count} 次（不计入可用率）</span>
          </div>
        )}
        {view.consecutive_fails > 0 && (
          <div className="pop-row">
            <span className="k">连续失败</span>
            <span className="warn">{view.consecutive_fails} 次</span>
          </div>
        )}
        {state === 'down' && view.changed_at > 0 && (
          <div className="pop-row">
            <span className="k">故障起始</span>
            <span>{formatFullTime(view.changed_at)}</span>
          </div>
        )}
        <div className="pop-row">
          <span className="k">下次探测</span>
          {/* 0 表示永不触发。必须说出来：节奏可在配置页改，
              挂着一个停止更新的绿灯是最坏的失效模式。 */}
          <span className={view.next_probe > 0 ? '' : 'warn'}>
            {view.next_probe > 0 ? formatFullTime(view.next_probe) : '已停用'}
          </span>
        </div>
      </div>

      <RecentProbes probes={probes} loading={loading} isAdmin={isAdmin} />
    </div>
  );
}

/** 近期探针序列。失败条目展开错因（仅管理员）。 */
function RecentProbes({
  probes,
  loading,
  isAdmin,
}: {
  probes: ProbeView[] | null;
  loading: boolean;
  isAdmin: boolean;
}) {
  if (loading || probes === null) {
    return (
      <div className="pop-note">
        <Spin size="small" /> 正在加载探针记录
      </div>
    );
  }
  if (probes.length === 0) {
    return <div className="pop-note">暂无探针记录</div>;
  }

  return (
    <div className="pop-dims">
      <div className="pop-dims-head">
        <span>近期探针</span>
        <span className="spacer" />
        <span className="muted">{probes.length} 条</span>
      </div>
      {probes.map((p, i) => (
        <ProbeRow key={`${p.probed_at}-${i}`} probe={p} isAdmin={isAdmin} />
      ))}
    </div>
  );
}

function ProbeRow({ probe, isAdmin }: { probe: ProbeView; isAdmin: boolean }) {
  const tone = probeTone(probe);
  return (
    <div className={`probe-row tone-${tone}`}>
      <span className="probe-time">{formatAgo(probe.probed_at)}</span>
      <span className={`probe-outcome tone-${tone}`}>{probeOutcomeLabel(probe.outcome)}</span>
      {/* 状态码仅管理员：它暴露上游行为细节（503 vs 401 的区别对外无意义） */}
      {isAdmin && probe.http_status !== undefined && (
        <span className="probe-status mono">{probe.http_status}</span>
      )}
      <span className="probe-latency">{formatLatency(probe.latency_ms)}</span>
      {isAdmin && probe.source && <span className="probe-src">{probeSourceLabel(probe.source)}</span>}
      {/* 错因原文仅管理员，且后端已抹凭据 */}
      {isAdmin && probe.error_message && (
        <span className="probe-err" title={probe.error_message}>
          {probe.error_message}
        </span>
      )}
    </div>
  );
}
