import type { RunView } from '../lib/types';
import { failureLabel, resolveVerdict, runTone } from '../lib/verdict';

const TONE_MARK: Record<string, string> = {
  up: '●',
  mid: '▲',
  down: '✕',
  none: '○',
};

/**
 * 判定标签。
 *
 * 对未知 verdictKey 优雅降级：原样显示字符串 + 中性灰，不崩不空白。
 * cctest 可能新增判定，而崩在未知枚举上会让整页白屏。
 */
export default function VerdictTag({ run }: { run: RunView | null }) {
  if (!run) {
    return <span className="tag none">{TONE_MARK.none} 无数据</span>;
  }

  const tone = runTone(run);

  if (run.status === 'failed') {
    return (
      <span className={`tag ${tone}`}>
        {TONE_MARK[tone]} {failureLabel(run) ?? '失败'}
      </span>
    );
  }
  if (run.status !== 'done') {
    return <span className="tag none">◌ 检测中</span>;
  }

  const verdict = resolveVerdict(run.verdict_key);
  return (
    <span className={`tag ${verdict.tone}`} title={verdict.known ? undefined : '未知判定取值'}>
      {TONE_MARK[verdict.tone]} {verdict.label}
    </span>
  );
}
