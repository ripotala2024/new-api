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

  const handleDownload = (trace: TraceRecord) => {
    // 构造 OSS 对象路径（假设后端在响应中返回了这个字段）
    // 如果没有，需要根据 token_id 和 session_id 构造
    const objectPath = `traces/token_${trace.token_id}/session_${trace.session_id}.jsonl`;
    window.open(getDownloadUrl(objectPath), '_blank');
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
                title="Download raw trace file"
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
