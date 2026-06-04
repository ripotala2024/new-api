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
import type { ErrorAggregation } from '../types';

interface Props {
  data: ErrorAggregation[];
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
  // 按 window_start 分组，按 error_code 列展开
  const grouped = new Map<string, Record<string, number | string>>();
  const errorCodes = new Set<string>();

  for (const item of data) {
    const key = item.window_start;
    if (!grouped.has(key)) {
      grouped.set(key, {
        time: new Date(item.window_start).toLocaleTimeString('zh-CN', {
          hour: '2-digit',
          minute: '2-digit',
        }),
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
