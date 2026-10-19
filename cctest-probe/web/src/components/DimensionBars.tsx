import { DIMENSION_LABELS, dimensionTone } from '../lib/verdict';

/** 11 维评分明细。仅管理员可见，未登录时后端不下发 scores 故不渲染。 */
export default function DimensionBars({ scores }: { scores: Record<string, number> }) {
  const entries = Object.entries(scores);
  if (entries.length === 0) return null;

  // 扣分的维度排前面：看明细的人关心的是哪里丢了分
  const sorted = [...entries].sort((a, b) => a[1] - b[1]);

  return (
    <div className="dim-grid">
      {sorted.map(([key, score]) => {
        const tone = dimensionTone(score);
        return (
          <div className="dim-row" key={key}>
            {/* 未列出的维度原样显示键名，不隐藏——cctest 新增维度时
                至少能看到它存在 */}
            <span className="dim-name">{DIMENSION_LABELS[key] ?? key}</span>
            <span className="dim-bar">
              <b className={tone} style={{ width: `${score * 10}%` }} />
            </span>
            <span className={`dim-value ${tone}`}>{score}</span>
          </div>
        );
      })}
    </div>
  );
}
