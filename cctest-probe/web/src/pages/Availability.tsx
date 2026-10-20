import { LoadingOutlined, ReloadOutlined, ThunderboltOutlined } from '@ant-design/icons';
import { Alert, Button, Collapse, Spin, Tag, Tooltip, message } from 'antd';
import { useCallback, useEffect, useState } from 'react';
import { useSearchParams } from 'react-router-dom';
import ProbeTooltip from '../components/ProbeTooltip';
import { fetchAvailability, triggerAvailProbe, triggerAvailProbeAll } from '../lib/api';
import {
  AVAIL_STATE_LABELS,
  availDisplayState,
  availTone,
  formatUptime,
} from '../lib/availability';
import { formatAgo, formatLatency } from '../lib/format';
import { useSession } from '../lib/session-context';
import type { AvailGroup, AvailModel, AvailabilityResponse } from '../lib/types';

/** 嵌入页自刷间隔。可用性是分钟级数据，比质量看板（5 分钟）更勤。 */
const EMBED_REFRESH_MS = 60 * 1000;

/** Tone → 卡片左侧色条类名。复用质量看板的四色约定，视觉保持一致。 */
const CARD_CLASS: Record<string, string> = {
  up: 'good',
  mid: 'warn',
  down: 'bad',
  none: 'void',
};

export default function Availability() {
  const { isAdmin, embedded } = useSession();
  const [data, setData] = useState<AvailabilityResponse | null>(null);
  const [loading, setLoading] = useState(true);
  const [probing, setProbing] = useState<string | null>(null);
  const [probingAll, setProbingAll] = useState(false);

  // 展开的分组记进 URL：23 条线路默认全折叠，而"把某条线路的视图发给
  // 同事"是排障时的常见动作。
  //
  // 嵌入页**不写** URL，只读：那是客户页面里的 iframe，我们改它的地址栏
  // 等于往别人的浏览历史里塞我们的 UI 状态。读仍然允许——运维可以用
  // /embed/availability?g=xxx 直接嵌一个默认展开某条线路的视图。
  const [params, setParams] = useSearchParams();
  const [localExpanded, setLocalExpanded] = useState<string[]>(
    () => params.get('g')?.split(',').filter(Boolean) ?? [],
  );
  const expanded = embedded ? localExpanded : (params.get('g')?.split(',').filter(Boolean) ?? []);
  const setExpanded = (keys: string[]) => {
    if (embedded) {
      setLocalExpanded(keys);
      return;
    }
    const next = new URLSearchParams(params);
    if (keys.length === 0) next.delete('g');
    else next.set('g', keys.join(','));
    setParams(next, { replace: true });
  };

  // silent 用于后台自刷：失败时不弹 toast。iframe 里冒出一条红色报错
  // 很突兀，而下一轮一分钟后会再试，上一轮的数据仍在显示。
  const load = useCallback(async (silent = false) => {
    setLoading(true);
    try {
      setData(await fetchAvailability());
    } catch (e) {
      if (!silent) message.error(e instanceof Error ? e.message : '加载失败');
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    void load();
  }, [load]);

  useEffect(() => {
    if (!embedded) return;
    const timer = setInterval(() => void load(true), EMBED_REFRESH_MS);
    return () => clearInterval(timer);
  }, [embedded, load]);

  const handleProbe = async (tier: string, group: string, model: string) => {
    const key = `${tier}|${group}|${model}`;
    setProbing(key);
    try {
      await triggerAvailProbe(tier, group, model);
      await load();
    } catch (e) {
      message.error(e instanceof Error ? e.message : '探测失败');
    } finally {
      setProbing(null);
    }
  };

  const handleProbeAll = async () => {
    setProbingAll(true);
    try {
      await triggerAvailProbeAll();
      await load();
    } catch (e) {
      message.error(e instanceof Error ? e.message : '探测失败');
    } finally {
      setProbingAll(false);
    }
  };

  const lastProbe = Math.max(
    0,
    ...(data?.tiers.flatMap((t) =>
      t.groups.flatMap((g) => g.models.map((m) => m.latest?.probed_at ?? 0)),
    ) ?? [0]),
  );

  if (loading && !data) {
    return (
      <div className="ccp-page" style={{ display: 'grid', placeItems: 'center', minHeight: 300 }}>
        <Spin />
      </div>
    );
  }

  return (
    <div className="ccp-page">
      <div className="page-head">
        <h2 className="page-title">模型可用性</h2>
        <span className="muted">{lastProbe ? `${formatAgo(lastProbe)}探测` : '暂无数据'}</span>
        <span className="spacer" />
        {isAdmin && (
          <Button
            size="small"
            type="primary"
            icon={<ThunderboltOutlined />}
            loading={probingAll}
            disabled={probing !== null}
            onClick={() => void handleProbeAll()}
          >
            {probingAll ? '探测中' : '立即全探'}
          </Button>
        )}
        {!embedded && (
          <Button
            size="small"
            icon={<ReloadOutlined />}
            onClick={() => void load(false)}
            disabled={probingAll}
          >
            刷新
          </Button>
        )}
      </div>

      {/* 总开关关掉时必须显眼提示：否则页面上一片灰卡，看着像服务全挂了，
          而真相是我们没在探。 */}
      {data && !data.enabled && (
        <Alert
          type="warning"
          showIcon
          message="可用性检测已停用"
          description="下方状态为最后一次探测的结果，不再更新。"
          style={{ marginBottom: 16 }}
        />
      )}

      {data?.tiers.map((tier) => (
        <section className="tier-section" key={tier.id}>
          <div className="tier-head">
            <span className="tag tier">{tier.name}</span>
            <span className="tier-id">{tier.id}</span>
            <span className="muted" style={{ fontSize: 12 }}>
              {tier.groups.length} 条线路 ·{' '}
              {tier.groups.reduce((n, g) => n + g.models.length, 0)} 个组合
            </span>
          </div>

          {tier.groups.length === 0 ? (
            // 空态要说清楚，不能让档位整个消失——消失会让人以为配置丢了。
            <div className="empty-hint">该档位未配置可用性检测</div>
          ) : (
            <Collapse
              // 23 个分组、349 张卡片一屏铺不开，默认折叠。
              // 展开态记进 URL，便于把某条线路的视图发给别人。
              //
              // 每个档位一个 Collapse，但共用同一份 activeKey。这依赖
              // rc-collapse 的一个前提：onItemClick 基于传入的**受控**
              // activeKey 增删（Collapse.js:57-70），不按本实例的面板集
              // 裁剪——所以跨档位的展开态不会互相清除。实测三档位三分组
              // 可同时展开。若将来该行为变了，表现是展开第二个档位时第一个
              // 悄悄折叠。
              activeKey={expanded}
              onChange={(keys) => setExpanded(Array.isArray(keys) ? keys : [keys])}
              items={tier.groups.map((g) => ({
                key: g.group_id,
                label: <GroupHeader group={g} />,
                children:
                  g.models.length === 0 ? (
                    <div className="empty-hint">该分组未配置模型</div>
                  ) : (
                    <div className="model-grid">
                      {g.models.map((m) => (
                        <AvailCard
                          key={m.model}
                          tierID={tier.id}
                          groupID={g.group_id}
                          view={m}
                          failThreshold={data.fail_threshold}
                          isAdmin={isAdmin}
                          busy={
                            probing === `${tier.id}|${g.group_id}|${m.model}` || probingAll
                          }
                          locked={probing !== null || probingAll}
                          onProbe={handleProbe}
                        />
                      ))}
                    </div>
                  ),
              }))}
            />
          )}
        </section>
      ))}
    </div>
  );
}

/**
 * 分组折叠头：线路名 + 聚合状态。
 *
 * 聚合由服务端算好（见 availGroupView）——折叠状态下这是唯一能看到的
 * 信息，必须一眼看出这条线路有没有问题。
 */
function GroupHeader({ group }: { group: AvailGroup }) {
  const total = group.models.length;
  return (
    <span style={{ display: 'inline-flex', alignItems: 'center', gap: 8, flexWrap: 'wrap' }}>
      <strong style={{ fontSize: 13 }}>{group.group_name || group.group_id}</strong>
      <span className="muted" style={{ fontFamily: 'var(--mono)', fontSize: 11 }}>
        {group.group_id}
      </span>
      {group.down_count > 0 && <Tag color="error">{group.down_count} 故障</Tag>}
      {group.up_count > 0 && <Tag color="success">{group.up_count} 正常</Tag>}
      {group.unknown_count > 0 && <Tag>{group.unknown_count} 未知</Tag>}
      <span className="muted" style={{ fontSize: 12 }}>
        {total} 个模型 · 可用率 {formatUptime(group.uptime_percent)}
      </span>
      {/* 仅管理员可见。标出来是因为这条线路的探针形状与其他不同，
          排障时需要知道。 */}
      {group.client_profile && (
        <Tooltip title="该线路要求 Claude Code 客户端特征，探针已按需附加">
          <Tag color="processing">CC 专用</Tag>
        </Tooltip>
      )}
    </span>
  );
}

/**
 * 可用性卡片。信息层级自上而下：
 *   模型名 → 大号状态 → 可用率 + 延迟 → 上次/下次探测
 *
 * 状态做成主体而非可用率，因为"现在通不通"是这个页面存在的理由；
 * 可用率是辅证（99% 听着不错，但此刻可能正挂着）。
 * 近期探针序列挂在 hover 气泡里，不占卡片版面。
 */
function AvailCard({
  tierID,
  groupID,
  view,
  failThreshold,
  isAdmin,
  busy,
  locked,
  onProbe,
}: {
  tierID: string;
  groupID: string;
  view: AvailModel;
  failThreshold: number;
  isAdmin: boolean;
  busy: boolean;
  locked: boolean;
  onProbe: (tier: string, group: string, model: string) => void;
}) {
  const state = availDisplayState(view, failThreshold);
  const tone = availTone(state);

  return (
    <div className={`mcard ${CARD_CLASS[tone]}${busy ? ' probing' : ''}`}>
      <div className="mcard-top">
        <span className="mcard-model static">{view.model}</span>
        {isAdmin && (
          <Button
            className="mcard-probe"
            size="small"
            type="text"
            icon={<ThunderboltOutlined />}
            loading={busy}
            disabled={locked && !busy}
            onClick={() => onProbe(tierID, groupID, view.model)}
            title="立即探测"
          />
        )}
      </div>

      <ProbeTooltip
        tierID={tierID}
        groupID={groupID}
        view={view}
        failThreshold={failThreshold}
        isAdmin={isAdmin}
      >
        <div className="mcard-score-wrap">
          <span className={`avail-state score-${tone}`}>{AVAIL_STATE_LABELS[state]}</span>
          <span className="avail-uptime">
            {formatUptime(view.uptime_percent)}
            <i>24h</i>
          </span>
        </div>
      </ProbeTooltip>

      <div className="mcard-meta">
        {busy ? (
          <span className="mcard-running">
            <LoadingOutlined spin />
            正在探测
          </span>
        ) : (
          <span>
            {view.latest
              ? `${formatAgo(view.latest.probed_at)}探测 · ${formatLatency(view.latest.latency_ms)}`
              : '从未探测'}
          </span>
        )}
      </div>
    </div>
  );
}
