import { Fragment, useState } from 'react';
import type { ErrorAggregation } from '../types';

interface Props {
  data: ErrorAggregation[];
}

const SOURCE_LABEL: Record<string, { text: string; cls: string }> = {
  mainstation: { text: '用户请求', cls: 'bg-blue-100 text-blue-800' },
  probe: { text: '探活', cls: 'bg-purple-100 text-purple-800' },
};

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
          <Fragment key={item.id}>
            <tr
              className="border-b cursor-pointer hover:bg-gray-50"
              onClick={() => setExpanded(expanded === item.id ? null : item.id)}
            >
              <td className="px-3 py-2 font-mono">{item.error_code}</td>
              <td className="px-3 py-2">
                {(() => {
                  const meta = SOURCE_LABEL[item.source] ?? { text: item.source, cls: 'bg-gray-100 text-gray-800' };
                  return (
                    <span className={`px-2 py-1 rounded text-xs ${meta.cls}`}>
                      {meta.text}
                    </span>
                  );
                })()}
              </td>
              <td className="px-3 py-2 text-right font-semibold">{item.count}</td>
              <td className="px-3 py-2 text-xs text-gray-600">
                {new Date(item.window_start).toLocaleString('zh-CN')}
              </td>
              <td className="px-3 py-2 truncate max-w-md">{item.sample}</td>
            </tr>
            {expanded === item.id && (
              <tr>
                <td colSpan={5} className="px-3 py-3 bg-gray-50 text-xs">
                  <pre className="whitespace-pre-wrap break-all">{item.sample}</pre>
                </td>
              </tr>
            )}
          </Fragment>
        ))}
      </tbody>
    </table>
  );
}
