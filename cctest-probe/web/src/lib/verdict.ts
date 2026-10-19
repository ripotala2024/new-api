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
 * 深测 100 是 11 维满分。
 */
const KNOWN_VERDICTS: Record<string, VerdictMeta> = {
  official: { label: '官方', tone: 'up', scope: 'deep' },
  official_flawed: { label: '官方·有瑕疵', tone: 'mid', scope: 'deep' },
  unofficial: { label: '非官方渠道', tone: 'down', scope: 'deep' },
  reversed: { label: '疑似逆向', tone: 'down', scope: 'deep' },
  not_claude: { label: '非目标模型', tone: 'down', scope: 'deep' },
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

/** 维度分（0-10）的色调 */
export function dimensionTone(score: number): Tone {
  if (score >= 9) return 'up';
  if (score >= 6) return 'mid';
  return 'down';
}

/** 11 维的中文名。未列出的维度原样显示键名，不隐藏。 */
export const DIMENSION_LABELS: Record<string, string> = {
  tag_check: '标签检测',
  stream_structure: '流结构校验',
  non_stream: '非流校验',
  websearch: 'WebSearch',
  signature_proto: '签名校验',
  output_config: '结构化输出',
  server_tool: '工具调用',
  knowledge: '知识库检测',
  model_attribution: '指纹归因',
  doc_recognition: '文档识别',
  image_recognition: '图片识别',
};

export const DEPTH_LABELS: Record<string, string> = {
  shallow: '浅测',
  deep: '深测',
};
