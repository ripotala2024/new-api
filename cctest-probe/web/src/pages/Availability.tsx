import { LoadingOutlined, ReloadOutlined, ThunderboltOutlined } from '@ant-design/icons';
import { Alert, Button, Spin, Tabs, Tag, Tooltip, message } from 'antd';
import { useCallback, useEffect, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { testingI18n } from '../lib/testing-i18n';
import { useSearchParams } from 'react-router-dom';
import ProbeTooltip from '../components/ProbeTooltip';
import { fetchAvailability, triggerAvailProbe, triggerAvailProbeAll } from '../lib/api';
import {
  AVAIL_STATE_LABELS,
  availDisplayState,
  availTone,
  formatUptime,
  sortAvailModels,
} from '../lib/availability';
import { formatAgo, formatLatency } from '../lib/format';
import { useSession } from '../lib/session-context';
import type { AvailGroup, AvailModel, AvailTier, AvailabilityResponse } from '../lib/types';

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

  // 选中的档位与分组记进 URL（?t=&g=）：一次只看一条线路，而"把某条线路
  // 的视图发给同事"是排障时的常见动作。
  //
  // 嵌入页**不写** URL，只读：那是客户页面里的 iframe，我们改它的地址栏
  // 等于往别人的浏览历史里塞我们的 UI 状态。读仍然允许——运维可以用
  // /embed/availability?t=tier2&g=tier2-g1 直接嵌一条指定线路的视图。
  const [params, setParams] = useSearchParams();
  const [local, setLocal] = useState<{ t: string | null; g: string | null }>(() => ({
    t: params.get('t'),
    g: params.get('g'),
  }));
  const wantTier = embedded ? local.t : params.get('t');
  const wantGroup = embedded ? local.g : params.get('g');
  const select = (tierID: string, groupID: string | null) => {
    if (embedded) {
      setLocal({ t: tierID, g: groupID });
      return;
    }
    const next = new URLSearchParams(params);
    next.set('t', tierID);
    // 切档位时清掉 g。留着上一档的 g 虽然渲染上会回落到首个分组，
    // 但地址栏里那个 id 就成了假信息，复制出去的链接会骗人。
    if (groupID) next.set('g', groupID);
    else next.delete('g');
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

  // 档位由 ?t= 定，但 ?g= 可以单独出现：分组 id 全局唯一，带着它就能反推
  // 档位。这样"只贴了分组链接"也能直接落到对的位置。两者都缺或都对不上
  // 时回落首档——Tab 式导航不能出现"什么都没选中"的状态。
  const tiers = data?.tiers ?? [];
  const tier =
    tiers.find((t) => t.id === wantTier) ??
    (wantGroup ? tiers.find((t) => t.groups.some((g) => g.group_id === wantGroup)) : undefined) ??
    tiers[0];
  // 默认选中首条**在跑**的线路，而不是配置里的第一条：后者若已停用，
  // 切到这一档的第一眼就是一屏不再更新的旧数据。显式带 ?g= 时仍然照跳——
  // 停用的线路要能按链接打开查看。
  const group =
    tier?.groups.find((g) => g.group_id === wantGroup) ??
    tier?.groups.find((g) => !g.disabled) ??
    tier?.groups[0];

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

      {/* 两层 Tab：档位 → 线路。23 条线路、349 张卡片，折叠列表要滚很久
          才找得到目标，而一次只看一条线路是实际的使用方式。
          两层都做成受控、内容自己渲染（不走 items.children），省掉切
          Tab 时把另外 22 条线路的卡片一并挂进 DOM。 */}
      {tiers.length > 0 && (
        <Tabs
          className="avail-tier-tabs"
          activeKey={tier?.id}
          onChange={(id) => select(id, null)}
          items={tiers.map((t) => ({ key: t.id, label: <TierTabLabel tier={t} /> }))}
        />
      )}

      {tier && tier.groups.length === 0 && (
        // 空态要说清楚，不能让档位整个消失——消失会让人以为配置丢了。
        <div className="empty-hint">该档位未配置可用性检测</div>
      )}

      {/* 第二层不用 antd Tabs：线路名是长中文，12 条就要 2353px，实测一行
          只放得下 5 条，其余躲进滑动条——那只是把"要滚很久才找到"从竖向
          搬成横向。换行的 pill 行能让一档的全部线路一屏可见。
          语义仍是 tab，所以保留 tablist/tab 角色与键盘可达的 button。 */}
      {tier && tier.groups.length > 0 && (
        <div className="avail-lines" role="tablist" aria-label="线路">
          {tier.groups.map((g) => (
            <button
              key={g.group_id}
              type="button"
              role="tab"
              aria-selected={g.group_id === group?.group_id}
              className={`avail-line${g.group_id === group?.group_id ? ' active' : ''}${
                g.disabled ? ' disabled' : ''
              }`}
              onClick={() => select(tier.id, g.group_id)}
            >
              {g.group_name || g.group_id}
              {/* 只标故障数与停用：pill 要窄，而"有没有问题"是未选中态唯一
                  需要看见的信息。完整聚合在下方 GroupHeader 里。
                  停用的线路不标故障数——它的状态停在最后一次结果，把那个
                  红数字摆出来会让人去查一个已经不在服务的线路。 */}
              {g.disabled ? (
                <Tag>已停用</Tag>
              ) : (
                g.down_count > 0 && <Tag color="error">{g.down_count}</Tag>
              )}
            </button>
          ))}
        </div>
      )}

      {data && group && (
        <div
          role="tabpanel"
          aria-label={group.group_name || group.group_id}
          className={group.disabled ? 'avail-panel-disabled' : undefined}
        >
          <GroupHeader group={group} />
          {/* 停用的线路只有管理员看得到（客户侧整个不下发），所以这条提示
              不必判角色。必须有：下方的卡片全是停用前的旧状态，而一屏绿灯
              会被读成"现在是好的"。 */}
          {group.disabled && (
            <Alert
              type="info"
              showIcon
              message="这条线路已停用"
              description="不再派发探针，客户侧看板也看不到它。下方是停用前最后一次探测的结果，不再更新。在检测配置页可以重新启用或清除它的历史数据。"
              style={{ marginBottom: 16 }}
            />
          )}
          {group.models.length === 0 ? (
            <div className="empty-hint">该分组未配置模型</div>
          ) : (
            <div className="model-grid">
              {sortAvailModels(group.models, data.fail_threshold).map((m) => (
                <AvailCard
                  key={m.model}
                  tierID={tier.id}
                  groupID={group.group_id}
                  view={m}
                  failThreshold={data.fail_threshold}
                  // 停用的线路不给手工探测按钮：后端会回 409，摆一个必然
                  // 失败的按钮只是在邀请人去撞那条错误。
                  isAdmin={isAdmin && !group.disabled}
                  busy={probing === `${tier.id}|${group.group_id}|${m.model}` || probingAll}
                  locked={probing !== null || probingAll}
                  onProbe={handleProbe}
                />
              ))}
            </div>
          )}
        </div>
      )}
    </div>
  );
}

/** 档位 Tab 标签：档名 + 规模。规模放这儿是因为切档前就想知道有多少条线路。 */
function TierTabLabel({ tier }: { tier: AvailTier }) {
  // 停用的线路不计入故障数与线路数：这两个数字回答的是"这一档现在有多少
  // 条线在跑、其中几条出了事"，把已下线的线路算进去会让档位标签长期挂着
  // 一个查不出所以然的红数字。
  const active = tier.groups.filter((g) => !g.disabled);
  const down = active.reduce((n, g) => n + g.down_count, 0);
  const disabled = tier.groups.length - active.length;
  return (
    <span className="avail-tab-label">
      <strong>{tier.name}</strong>
      <span className="muted">
        {active.length} 条线路{disabled > 0 ? ` · 停用 ${disabled}` : ''}
      </span>
      {/* 故障数上提到档位标签：不切过去也能看出哪一档出了事。 */}
      {down > 0 && <Tag color="error">{down}</Tag>}
    </span>
  );
}

/**
 * 当前线路的概况条：线路 id + 聚合状态。
 *
 * 聚合由服务端算好（见 availGroupView）。线路名已在 Tab 上，这里补的是
 * Tab 放不下的部分——id（排障要拿它查日志）和逐项计数。
 */
function GroupHeader({ group }: { group: AvailGroup }) {
  const total = group.models.length;
  return (
    <div className="group-head">
      <span className="tier-id">{group.group_id}</span>
      {/* 停用标记放在最前：下方的状态与可用率都是停用前的旧数据，
          不先说清这件事，那些数字会被当成现状读。 */}
      {group.disabled && <Tag>已停用</Tag>}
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
    </div>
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
  const { t } = useTranslation(undefined, { i18n: testingI18n });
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
            disabled={!!view.skip_reason || (locked && !busy)}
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
          <span className={`avail-state score-${tone}`}>
            {view.skip_reason ? t(view.skip_reason) : AVAIL_STATE_LABELS[state]}
          </span>
          <span className="avail-uptime">
            {view.skip_reason ? '—' : formatUptime(view.uptime_percent)}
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
