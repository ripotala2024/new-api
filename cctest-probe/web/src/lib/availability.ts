import type { AvailModel, AvailStatus, ProbeView } from './types';
import type { Tone } from './verdict';

/**
 * 卡片的展示态。比后端的三态多两个，因为"没有数据"有两种成因，
 * 对运维的下一步动作指向完全不同：
 *
 *   - never   从未探测过（新加的模型、刚清理完的库）→ 等下一轮就有了
 *   - probing 探针侧异常（我们自己的网络/DNS/出口有问题）→ 该查我们自己
 *
 * 两者共用灰色（都不是目标站的问题，不能标红），但文案必须不同。
 */
export type AvailDisplayState = 'up' | 'down' | 'never' | 'probing' | 'watching';

/**
 * 判定卡片的展示态。
 *
 * 为什么不直接用后端的 status：status 只回答"目标站是否可用"，而卡片还要
 * 回答"这个结论可信吗"。连败中但未达阈值（watching）与探针侧异常
 * （probing）在 status 里都是 unknown 或旧值，但页面上该各有说法。
 */
export function availDisplayState(m: AvailModel, failThreshold: number): AvailDisplayState {
  // 最新一条属探针侧异常轮 → 我们此刻对目标站无知。
  // 优先于 status：status 可能还停在上一次的有效结论上。
  if (m.skip_reason) return 'never';
  if (m.latest && isProbeSideProbe(m.latest)) return 'probing';

  // 没有任何记录 → 从未探测。先判这个：unknown + 无记录是冷启动，
  // 与"正在累积判定"是两回事。
  if (!m.latest) return 'never';

  // 连败中但未达阈值 → 观察中。
  //
  // **必须在 up/down 之前判**：稳定运行的模型刚开始失败时 status 仍是
  // up（计数未达阈值不翻转），若先判 status 就会显示纯绿「正常」而没有
  // 任何预警——而这恰是最该预警的时刻。恢复中同理。
  if (m.consecutive_fails > 0 && m.consecutive_fails < failThreshold) return 'watching';

  if (m.status === 'down') return 'down';
  if (m.status === 'up') return 'up';

  // status 是 unknown 且没在连败：冷启动期正在累积连胜。
  return 'never';
}

/**
 * isProbeSideProbe 判断一条探针是否属探针侧异常轮。
 *
 * 判据是 round_verdict（管理员）或归并后的 no_data（未登录）——
 * **不能看 outcome**：正常轮里的 transport_error 是真故障，看 outcome
 * 会把目标站连不上误标成"我们的网络有问题"，并引导运维去查错方向。
 */
function isProbeSideProbe(p: ProbeView): boolean {
  if (p.round_verdict) return p.round_verdict === 'probe_side';
  return p.outcome === 'no_data';
}

/** 展示态 → 卡片色条。复用质量看板的四色类名，视觉保持一致。 */
export function availTone(state: AvailDisplayState): Tone {
  switch (state) {
    case 'up':
      return 'up';
    case 'watching':
      return 'mid';
    case 'down':
      return 'down';
    // never 与 probing 都不是目标站的问题，一律灰色。
    default:
      return 'none';
  }
}

export const AVAIL_STATE_LABELS: Record<AvailDisplayState, string> = {
  up: '正常',
  down: '故障',
  watching: '观察中',
  never: '从未探测',
  probing: '探针侧异常',
};

/**
 * 卡片排序权重：正常在前，故障在后。
 *
 * 一条线路最多 23 张卡片、四色混排，红绿交错时"这条线路坏了几个"
 * 要靠逐张数。按态聚堆后扫一眼就知道，红色块的起点就是分界线。
 *
 * 中间三态排在二者之间，按"要不要管"递减：watching 是正在恶化的
 * 正常模型（最该先看），probing 是我们自己的问题，never 等下一轮
 * 就有了。
 */
const AVAIL_STATE_ORDER: Record<AvailDisplayState, number> = {
  up: 0,
  watching: 1,
  probing: 2,
  never: 3,
  down: 4,
};

/**
 * 按展示态排序模型卡片，不改原数组。
 *
 * 同态内保持后端下发的顺序（即配置里的模型清单顺序）——那是运维自己
 * 排的，卡片位置在相邻两轮之间不该无故跳动。Array.sort 在 ES2019 起
 * 保证稳定，故只比权重即可。
 */
export function sortAvailModels(models: AvailModel[], failThreshold: number): AvailModel[] {
  return models
    .slice()
    .sort(
      (a, b) =>
        AVAIL_STATE_ORDER[availDisplayState(a, failThreshold)] -
        AVAIL_STATE_ORDER[availDisplayState(b, failThreshold)],
    );
}

/**
 * 展示态的一句话说明，挂在卡片与气泡上。
 *
 * probing 与 never 的文案刻意点明"不是目标站的问题"——否则灰色卡片
 * 看着像故障，而运维会去查上游。
 */
export const AVAIL_STATE_HINTS: Record<AvailDisplayState, string> = {
  up: '连续探测成功',
  down: '连续探测失败，已达故障阈值',
  watching: '出现失败但未达故障阈值，正在观察',
  never: '还没有探测记录，等下一轮',
  probing: '探针自身无法到达目标站，与目标站状态无关',
};

/** 单条探针结果的标签。四态与公开面三类都覆盖。 */
export const PROBE_OUTCOME_LABELS: Record<string, string> = {
  ok: '成功',
  http_error: 'HTTP 错误',
  bad_response: '响应异常',
  transport_error: '连接失败',
  failed: '失败',
  no_data: '无有效观测',
  probe_side: '探针侧异常',
};

export const probeOutcomeLabel = (outcome: string): string =>
  PROBE_OUTCOME_LABELS[outcome] ?? outcome;

/**
 * 单条探针的色调，用于气泡里的序列。
 *
 * 收整条记录而非只收 outcome：探针侧异常要靠 round_verdict 判，
 * 而正常轮的 transport_error 是真失败该标红。
 */
export function probeTone(p: ProbeView): Tone {
  if (p.outcome === 'ok') return 'up';
  if (isProbeSideProbe(p)) return 'none';
  return 'down';
}

/**
 * 格式化可用率。null 表示窗口内没有有效样本。
 *
 * 必须显示成 "—" 而非 "0%"：后者在页面上等于说服务全程挂着，
 * 而真相是我们还没攒够样本。
 */
export const formatUptime = (pct: number | null): string =>
  pct === null ? '—' : `${pct.toFixed(pct >= 99.95 || pct === 0 ? 0 : 2)}%`;

/** 探针来源标签，仅管理员可见（未登录拿不到 source 字段）。 */
export const probeSourceLabel = (source?: ProbeView['source']): string =>
  source === 'manual' ? '手工' : '定时';

/** 把后端三态映射成中文，供配置页等不需要展示态的地方用。 */
export const AVAIL_STATUS_LABELS: Record<AvailStatus, string> = {
  up: '正常',
  down: '故障',
  unknown: '未知',
};
