import type { RunView } from './types';

/** 状态色档位，对应 theme.css 的 --st-* 变量 */
export type Tone = 'up' | 'mid' | 'down' | 'none';

interface VerdictMeta {
  label: string;
  tone: Tone;
  /** 深测判定与浅测判定是两套体系，标出来便于解释分数含义 */
  scope: 'deep' | 'shallow';
}

/**
 * 已知判定的展示映射。
 *
 * 深测五值来自官方文档；浅测两值来自实测（文档未记载）。
 * 两套体系的分数不可互比：浅测 100 只代表归因一维满分，
 * 深测 100 是全维度满分（claude 11 维、codex 8 维，满分和同为 110）。
 */
const KNOWN_VERDICTS: Record<string, VerdictMeta> = {
  official: { label: '官方', tone: 'up', scope: 'deep' },
  official_flawed: { label: '官方·有瑕疵', tone: 'mid', scope: 'deep' },
  unofficial: { label: '非官方渠道', tone: 'down', scope: 'deep' },
  reversed: { label: '疑似逆向', tone: 'down', scope: 'deep' },
  not_claude: { label: '非目标模型', tone: 'down', scope: 'deep' },
  // codex_* 为 gpt 模型的判定取值，文档未记载，来自实测（库中已出现 6 条）。
  // 缺这两个会让 gpt 卡片的标签显示成原始键名且染成中性灰，
  // 看起来像"未知判定"而实际是正常结果。
  codex_official: { label: '官方', tone: 'up', scope: 'deep' },
  codex_flawed: { label: '官方·有瑕疵', tone: 'mid', scope: 'deep' },
  attr_match: { label: '归因一致', tone: 'up', scope: 'shallow' },
  attr_uncertain: { label: '归因存疑', tone: 'mid', scope: 'shallow' },
};

/**
 * 解析判定的展示信息。
 *
 * 未知取值**不报错也不留空**：原样显示字符串并用中性灰。cctest 可能新增
 * 判定（spec §12 记录浅测疑似存在未观测到的第三种取值），崩在未知枚举上
 * 会让整页白屏，而丢掉这条记录等于丢掉一次已付费的检测结果。
 */
export function resolveVerdict(key: string | undefined): VerdictMeta & { known: boolean } {
  if (!key) return { label: '无数据', tone: 'none', scope: 'shallow', known: false };

  const meta = KNOWN_VERDICTS[key];
  if (meta) return { ...meta, known: true };

  return { label: key, tone: 'none', scope: 'shallow', known: false };
}

/** 一条记录在列表里的整体色调，失败态优先于判定 */
export function runTone(run: RunView | null): Tone {
  if (!run) return 'none';

  if (run.status === 'failed') {
    // 「未测到」是我们的监控失效，不该显示成服务异常；
    // 「异常」才是目标站真有问题。
    const kind = run.failure_class ?? run.failure_kind;
    if (kind === 'no_data' || kind === 'platform_error' || kind === 'timeout') {
      return 'none';
    }
    return 'down';
  }
  if (run.status !== 'done') return 'none';
  return resolveVerdict(run.verdict_key).tone;
}

/** 失败记录的人话说明 */
export function failureLabel(run: RunView): string | null {
  if (run.status !== 'failed') return null;

  const kind = run.failure_class ?? run.failure_kind;
  switch (kind) {
    case 'no_data':
    case 'platform_error':
      return '未测到（检测平台不可用）';
    case 'timeout':
      return '未测到（检测超时）';
    case 'abnormal':
    case 'target_error':
      return '异常（本站返回错误）';
    default:
      return '未测到';
  }
}

/**
 * 各维度满分。
 *
 * **不是所有维度都满分 10**，这是实测出来的（文档未记载）：codex 体系里
 * behavior_probes 满 25、reasoning_signature 满 20、identity 满 15。
 * 按 10 分制画进度条会让这三维溢出到 240%/200%/150%，视觉上全是满格。
 *
 * 两套体系的满分和都是 110，所以 total 仍可横向比较：
 *   claude：11 维 × 10 = 110
 *   codex ：25 + 20 + 15 + 10×5 = 110
 * 实测核对：24+15+10+10+10+20+10+10 = 109 → 109/110 ≈ 99，与返回的 total 一致。
 */
const DIMENSION_MAX: Record<string, number> = {
  behavior_probes: 25,
  reasoning_signature: 20,
  identity: 15,
};

/** 某维度的满分，未知维度按 10 处理（cctest 新增维度时的保守默认） */
export const dimensionMax = (key: string): number => DIMENSION_MAX[key] ?? 10;

/**
 * 维度分的色调，按得分率而非绝对分判定。
 * behavior_probes 拿 15 分是 60%（扣分），按绝对分会被误判成满分绿。
 */
export function dimensionTone(score: number, max: number): Tone {
  const ratio = max > 0 ? score / max : 0;
  if (ratio >= 0.9) return 'up';
  if (ratio >= 0.6) return 'mid';
  return 'down';
}

/**
 * 维度展示名，与官网检测结果的指标名称保持一致。
 * claude 与 codex 是两套不相交的维度体系，这里合并收录。
 * 未列出的维度原样显示键名，不隐藏——cctest 新增维度时至少能看到它存在。
 */
export const DIMENSION_LABELS: Record<string, string> = {
  // claude 体系（11 维）
  tag_check: 'Token 注入',
  stream_structure: '流结构校验',
  non_stream: '非流结构校验',
  websearch: 'WebSearch',
  signature_proto: '签名校验',
  output_config: '结构化输出',
  server_tool: '工具调用',
  knowledge: '知识库检测',
  model_attribution: 'LLM 指纹验证',
  doc_recognition: '文档识别',
  image_recognition: '图片识别',
  // codex 体系（8 维）：前四项为 claude 体系没有的维度
  behavior_probes: '行为探针',
  reasoning_signature: '推理签名',
  identity: '身份自述',
  tool_call: '工具调用',
};

/**
 * 检测协议族的中文名。这是 cctest 用哪套检测流程跑的，
 * 不是上游渠道标识（stream_channel 那种 anthropic 是上游原样返回的值，
 * 属于物证，不翻译）。
 */
export const PROVIDER_LABELS: Record<string, string> = {
  claude: 'Claude 协议',
  codex: 'Codex 协议',
};

/**
 * 指纹归因的家族名。这是 cctest 指纹库的分类结论，属于检测输出，故翻译。
 * 未收录的家族原样显示——指纹库会扩充，显示原值比显示空白有用。
 */
export const FAMILY_LABELS: Record<string, string> = {
  claude: 'Claude 系',
  codex: 'Codex 系',
  gpt: 'GPT 系',
  gemini: 'Gemini 系',
  unknown: '无法归类',
};

export const DEPTH_LABELS: Record<string, string> = {
  shallow: '浅测',
  deep: '深测',
};
