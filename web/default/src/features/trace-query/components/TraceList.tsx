import React from 'react';
import type { TraceRecord } from '../types';
import TraceDetail from './TraceDetail';

interface TraceListProps {
  traces: TraceRecord[];
}

const TraceList: React.FC<TraceListProps> = ({ traces }) => {
  const [expandedIndex, setExpandedIndex] = React.useState<number | null>(null);

  const toggleExpand = (index: number) => {
    setExpandedIndex(expandedIndex === index ? null : index);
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
