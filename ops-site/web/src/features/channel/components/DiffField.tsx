import { AlertCircle, HelpCircle } from 'lucide-react';

type DiffType = 'equal' | 'conflict' | 'system-only' | 'upstream-only' | 'unavailable' | 'both-null';

interface DiffFieldProps {
  label: string;
  systemValue: string | number | null;
  upstreamValue: string | number | null;
}

function getDiffType(systemValue: string | number | null, upstreamValue: string | number | null): DiffType {
  if (upstreamValue === null && systemValue !== null) {
    return 'unavailable';
  }

  if (systemValue !== null && upstreamValue !== null) {
    return systemValue === upstreamValue ? 'equal' : 'conflict';
  }

  if (systemValue !== null) return 'system-only';
  if (upstreamValue !== null) return 'upstream-only';

  return 'both-null';
}

export function DiffField({ label, systemValue, upstreamValue }: DiffFieldProps) {
  const diffType = getDiffType(systemValue, upstreamValue);

  const renderValue = (value: string | number | null, side: 'system' | 'upstream') => {
    if (value === null) {
      if (diffType === 'unavailable' && side === 'upstream') {
        return (
          <span className="text-gray-400 cursor-help" title="上游未返回此字段或解析失败">
            unavailable <HelpCircle className="inline w-4 h-4" />
          </span>
        );
      }
      return <span className="text-gray-500">—</span>;
    }

    const isConflict = diffType === 'conflict';
    const className = isConflict ? 'text-red-600 font-semibold' : 'text-gray-900';

    return (
      <div className="flex items-center gap-2">
        <span className={className}>{String(value)}</span>
        {isConflict && <AlertCircle className="w-4 h-4 text-red-600" />}
        {diffType === 'system-only' && side === 'system' && (
          <span className="px-2 py-1 text-xs bg-yellow-100 text-yellow-800 border border-yellow-300 rounded">
            系统侧独有
          </span>
        )}
        {diffType === 'upstream-only' && side === 'upstream' && (
          <span className="px-2 py-1 text-xs bg-yellow-100 text-yellow-800 border border-yellow-300 rounded">
            上游侧独有
          </span>
        )}
      </div>
    );
  };

  return (
    <div className="py-3 border-b border-gray-200">
      <div className="text-sm font-medium text-gray-700 mb-2">{label}</div>
      <div className="grid grid-cols-2 gap-4">
        <div>{renderValue(systemValue, 'system')}</div>
        <div>{renderValue(upstreamValue, 'upstream')}</div>
      </div>
    </div>
  );
}
