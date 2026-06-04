import { useState } from 'react';
import type { ErrorAggregation } from '../types';

interface Props {
  data: ErrorAggregation[];
}

export function ErrorListTable({ data }: Props) {
  const [expanded, setExpanded] = useState<number | null>(null);

  if (data.length === 0) {
    return <div className="text-center text-gray-500 py-4">暂无错误记录</div>;
  }

  return (
    <table className="w-full text-sm">
      <thead className="bg-gray-50">
        <tr>
          <th className="px-3 py-2 text-left">错误码</th>
          <th className="px-3 py-2 text-left">来源</th>
          <th className="px-3 py-2 text-right">次数</th>
          <th className="px-3 py-2 text-left">时间窗</th>
          <th className="px-3 py-2 text-left">样例</th>
        </tr>
      </thead>
      <tbody>
        {data.map((item) => (
          <>
            <tr
              key={item.id}
              className="border-b cursor-pointer hover:bg-gray-50"
              onClick={() => setExpanded(expanded === item.id ? null : item.id)}
            >
              <td className="px-3 py-2 font-mono">{item.error_code}</td>
              <td className="px-3 py-2">
                <span
                  className={`px-2 py-1 rounded text-xs ${
                    item.source === 'mainstation'
                      ? 'bg-blue-100 text-blue-800'
                      : 'bg-purple-100 text-purple-800'
                  }`}
                >
                  {item.source === 'mainstation' ? '用户请求' : '探活'}
                </span>
              </td>
              <td className="px-3 py-2 text-right font-semibold">{item.count}</td>
              <td className="px-3 py-2 text-xs text-gray-600">
                {new Date(item.window_start).toLocaleString('zh-CN')}
              </td>
              <td className="px-3 py-2 truncate max-w-md">{item.sample}</td>
            </tr>
            {expanded === item.id && (
              <tr key={`${item.id}-expanded`}>
                <td colSpan={5} className="px-3 py-3 bg-gray-50 text-xs">
                  <pre className="whitespace-pre-wrap break-all">{item.sample}</pre>
                </td>
              </tr>
            )}
          </>
        ))}
      </tbody>
    </table>
  );
}
