import { useState } from 'react';
import { CheckCircle, AlertTriangle, ChevronDown, ChevronUp } from 'lucide-react';

interface ModelsDiffProps {
  systemModels: string[];
  upstreamModels: string[] | null;
}

function categorizeModels(system: string[], upstream: string[] | null) {
  if (upstream === null) {
    return { common: [], systemOnly: system, upstreamOnly: [] };
  }

  const systemSet = new Set(system);
  const upstreamSet = new Set(upstream);

  const common = system.filter(m => upstreamSet.has(m));
  const systemOnly = system.filter(m => !upstreamSet.has(m));
  const upstreamOnly = upstream.filter(m => !systemSet.has(m));

  return { common, systemOnly, upstreamOnly };
}

function ModelList({ models, threshold = 10 }: { models: string[]; threshold?: number }) {
  const [expanded, setExpanded] = useState(models.length <= threshold);

  const displayModels = expanded ? models : models.slice(0, threshold);

  return (
    <div>
      <div className="flex flex-wrap gap-2 mt-2">
        {displayModels.map(m => (
          <span key={m} className="px-2 py-1 text-sm bg-gray-100 text-gray-800 rounded">
            {m}
          </span>
        ))}
      </div>
      {models.length > threshold && (
        <button
          onClick={() => setExpanded(!expanded)}
          className="mt-2 text-sm text-blue-600 hover:text-blue-800 flex items-center gap-1"
        >
          {expanded ? (
            <>收起 <ChevronUp className="w-4 h-4" /></>
          ) : (
            <>展开全部 ({models.length}) <ChevronDown className="w-4 h-4" /></>
          )}
        </button>
      )}
    </div>
  );
}

export function ModelsDiff({ systemModels, upstreamModels }: ModelsDiffProps) {
  const { common, systemOnly, upstreamOnly } = categorizeModels(systemModels, upstreamModels);
  const [commonExpanded, setCommonExpanded] = useState(false);

  return (
    <div className="space-y-4">
      {/* 共有模型（默认折叠） */}
      {common.length > 0 && (
        <div>
          <button
            onClick={() => setCommonExpanded(!commonExpanded)}
            className="flex items-center gap-2 text-sm font-medium text-gray-700 hover:text-gray-900"
          >
            <CheckCircle className="w-5 h-5 text-green-500" />
            <span>共有模型 ({common.length})</span>
            {commonExpanded ? <ChevronUp className="w-4 h-4" /> : <ChevronDown className="w-4 h-4" />}
          </button>
          {commonExpanded && <ModelList models={common} threshold={10} />}
        </div>
      )}

      {/* 系统侧独有 */}
      {systemOnly.length > 0 && (
        <div>
          <div className="flex items-center gap-2 text-sm font-medium text-gray-700">
            <AlertTriangle className="w-5 h-5 text-yellow-500" />
            <span>系统侧独有</span>
            <span className="px-2 py-1 text-xs bg-yellow-100 text-yellow-800 border border-yellow-300 rounded">
              {systemOnly.length}
            </span>
          </div>
          <ModelList models={systemOnly} threshold={10} />
        </div>
      )}

      {/* 上游侧独有 */}
      {upstreamOnly.length > 0 && (
        <div>
          <div className="flex items-center gap-2 text-sm font-medium text-gray-700">
            <AlertTriangle className="w-5 h-5 text-yellow-500" />
            <span>上游侧独有</span>
            <span className="px-2 py-1 text-xs bg-yellow-100 text-yellow-800 border border-yellow-300 rounded">
              {upstreamOnly.length}
            </span>
          </div>
          <ModelList models={upstreamOnly} threshold={10} />
        </div>
      )}
    </div>
  );
}
