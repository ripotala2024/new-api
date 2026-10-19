import type { RunView } from '../lib/types';
import { runTone } from '../lib/verdict';

const POINTS = 7;

/**
 * 迷你趋势条。自绘而非引图表库——这种柱状图用 flex + 百分比高度足够，
 * 为两个简单图形引 echarts/recharts 不值当。
 *
 * 入参必须是**单一深度**的记录：浅测与深测的 total 不可比，混在一条
 * 序列里会让趋势图得出错误结论。
 */
export default function Sparkline({ runs }: { runs: RunView[] }) {
  // 后端按时间倒序返回，这里转正序让最新在右
  const points = runs.slice(0, POINTS).reverse();
  const padded = [...Array(Math.max(0, POINTS - points.length)).fill(null), ...points] as Array<
    RunView | null
  >;

  return (
    <span className="sparkline" aria-label="近期趋势">
      {padded.map((run, i) => {
        const tone = runTone(run);
        // 无分数的点给一个矮基线，让"没测到"与"低分"在视觉上可分
        const height = run?.total_score !== undefined ? Math.max(run.total_score, 4) : 12;
        return <i key={i} className={tone} style={{ height: `${height}%` }} />;
      })}
    </span>
  );
}
