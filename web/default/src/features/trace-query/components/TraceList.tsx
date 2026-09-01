import React from 'react';
import type { TraceRecord } from '../types';
import TraceDetail from './TraceDetail';
import { getDownloadUrl } from '../api';

interface TraceListProps {
  traces: TraceRecord[];
}

const TraceList: React.FC<TraceListProps> = ({ traces }) => {
  const [expandedIndex, setExpandedIndex] = React.useState<number | null>(null);

  const toggleExpand = (index: number) => {
    setExpandedIndex(expandedIndex === index ? null : index);
  };

  // 对象键只能来自后端：新路径含令牌名称与月份目录，前端两者都不掌握。
  // 早前这里按 traces/token_{id}/session_{sid}.jsonl 拼接，token_ 前缀是
  // 写入侧从未产出过的格式，下载因此恒定失败。
  const handleDownload = (trace: TraceRecord) => {
    if (!trace.object_key) {
      return;
    }
    window.open(getDownloadUrl(trace.object_key), '_blank');
  };

  return (
    <div className="trace-list">
      <h2>Traces ({traces.length} records)</h2>

      <div className="trace-items">
        {traces.map((trace, index) => (
          <div key={trace.flow_id || index} className="trace-item">
            <div
              className="trace-header"
              onClick={() => toggleExpand(index)}
            >
              <span className="trace-time">{trace.timestamp}</span>
              <span className="trace-model">
                {trace.request?.model || 'Unknown Model'}
              </span>
              {typeof trace.status === 'number' && (
                <span
                  className={`trace-status ${trace.status >= 400 ? 'trace-status-error' : 'trace-status-ok'}`}
                >
                  {trace.status}
                </span>
              )}
              <span className="trace-duration">{trace.duration.toFixed(2)}s</span>
              {trace.token_name && (
                <span className="trace-token-name">{trace.token_name}</span>
              )}
              {trace.token_key && (
                <span className="trace-token-key">{trace.token_key}</span>
              )}
              <button
                className="trace-download-btn"
                onClick={(e) => {
                  e.stopPropagation();
                  handleDownload(trace);
                }}
                disabled={!trace.object_key}
                title={
                  trace.object_key
                    ? 'Download raw trace file'
                    : 'Source object unavailable for this record'
                }
              >
                ⬇
              </button>
              <span className="trace-toggle">
                {expandedIndex === index ? '▼' : '▶'}
              </span>
            </div>

            {expandedIndex === index && (
              <TraceDetail trace={trace} />
            )}
          </div>
        ))}
      </div>
    </div>
  );
};

export default TraceList;
