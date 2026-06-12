import {
  BarChart,
  Bar,
  XAxis,
  YAxis,
  CartesianGrid,
  Tooltip,
  Legend,
  ResponsiveContainer,
} from 'recharts';
// 结构性子集：渠道详情的 ErrorAggregation 与大屏的归一化趋势点均满足
export interface TrendDatum {
  window_start: string;
  error_code: string;
  count: number;
}

interface Props {
  data: TrendDatum[];
}

const COLORS = [
  '#ef4444',
  '#f97316',
  '#eab308',
  '#22c55e',
  '#3b82f6',
  '#8b5cf6',
  '#ec4899',
];

export function ErrorTrendChart({ data }: Props) {
  // 数据跨度超过 24h 时 X 轴带月日，否则只显示时分
  let minTs = Infinity;
  let maxTs = -Infinity;
  for (const item of data) {
    const ts = new Date(item.window_start).getTime();
    if (ts < minTs) minTs = ts;
    if (ts > maxTs) maxTs = ts;
  }
  const spansDays = maxTs - minTs > 24 * 3600 * 1000;
  const fmtLabel = (iso: string) =>
    spansDays
      ? new Date(iso).toLocaleString('zh-CN', { month: 'numeric', day: 'numeric', hour: '2-digit' })
      : new Date(iso).toLocaleTimeString('zh-CN', { hour: '2-digit', minute: '2-digit' });

  // 按 window_start 分组，按 error_code 列展开
  const grouped = new Map<string, Record<string, number | string>>();
  const errorCodes = new Set<string>();

  for (const item of data) {
    const key = item.window_start;
    if (!grouped.has(key)) {
      grouped.set(key, {
        time: fmtLabel(item.window_start),
        // 保留原始时间用于排序
        _raw: item.window_start,
      });
    }
    const row = grouped.get(key)!;
    row[item.error_code] = ((row[item.error_code] as number) || 0) + item.count;
    errorCodes.add(item.error_code);
  }

  const chartData = Array.from(grouped.values()).sort((a, b) =>
    String(a._raw).localeCompare(String(b._raw)),
  );
  const codes = Array.from(errorCodes);

  if (chartData.length === 0) {
    return <div className="text-center text-gray-500 py-8">暂无错误数据</div>;
  }

  return (
    <ResponsiveContainer width="100%" height={300}>
      <BarChart data={chartData}>
        <CartesianGrid strokeDasharray="3 3" />
        <XAxis dataKey="time" />
        <YAxis />
        <Tooltip />
        <Legend />
        {codes.map((code, idx) => (
          <Bar
            key={code}
            dataKey={code}
            stackId="a"
            fill={COLORS[idx % COLORS.length]}
          />
        ))}
      </BarChart>
    </ResponsiveContainer>
  );
}
