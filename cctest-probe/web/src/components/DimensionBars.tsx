import { DIMENSION_LABELS, dimensionMax, dimensionTone } from '../lib/verdict';

/**
 * 维度评分明细。两种角色都可见——只摆总分不摆扣分项，是在要求
 * 用户无条件信任那个数字。
 *
 * 维度数与满分随 provider 而变（claude 11 维全 10 分制，codex 8 维且
 * behavior_probes/reasoning_signature/identity 满分分别为 25/20/15），
 * 故一律按满分归一，不写死 10 分制。
 */
export default function DimensionBars({ scores }: { scores: Record<string, number> }) {
  const entries = Object.entries(scores);
  if (entries.length === 0) return null;

  // 按得分率排序，扣分的维度排前面：看明细的人关心的是哪里丢了分。
  // 用得分率而非绝对分，否则 behavior_probes 的 24/25 会排在
  // 满分的 model_attribution 10/10 后面。
  const sorted = entries
    .map(([key, score]) => ({ key, score, max: dimensionMax(key) }))
    .sort((a, b) => a.score / a.max - b.score / b.max || a.key.localeCompare(b.key));

  return (
    <div className="dim-grid">
      {sorted.map(({ key, score, max }) => {
        const tone = dimensionTone(score, max);
        return (
          <div className={`dim-row ${score === 0 ? 'zero' : ''}`} key={key}>
            {/* 未列出的维度原样显示键名，不隐藏——cctest 新增维度时
                至少能看到它存在 */}
            <span className="dim-name">{DIMENSION_LABELS[key] ?? key}</span>
            <span className="dim-bar">
              <b className={tone} style={{ width: `${(score / max) * 100}%` }} />
            </span>
            <span className={`dim-value ${tone}`}>{max === 10 ? score : `${score}/${max}`}</span>
          </div>
        );
      })}
    </div>
  );
}
