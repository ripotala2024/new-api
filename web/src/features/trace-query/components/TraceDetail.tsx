import React from 'react';
import type { TraceRecord } from '../types';

interface TraceDetailProps {
  trace: TraceRecord;
}

const TraceDetail: React.FC<TraceDetailProps> = ({ trace }) => {
  const [activeTab, setActiveTab] = React.useState<'request' | 'response'>('request');

  return (
    <div className="trace-detail">
      <div className="trace-meta">
        <div className="meta-item">
          <strong>Flow ID:</strong> {trace.flow_id}
        </div>
        <div className="meta-item">
          <strong>Duration:</strong> {trace.duration.toFixed(3)}s
        </div>
        {typeof trace.status === 'number' && (
          <div className="meta-item">
            <strong>Status:</strong> {trace.status}
          </div>
        )}
        {trace.instance_id && (
          <div className="meta-item">
            <strong>Instance:</strong> {trace.instance_id}
          </div>
        )}
      </div>

      <div className="trace-tabs">
        <button
          type="button"
          className={`tab ${activeTab === 'request' ? 'active' : ''}`}
          onClick={() => setActiveTab('request')}
        >
          Request
        </button>
        <button
          type="button"
          className={`tab ${activeTab === 'response' ? 'active' : ''}`}
          onClick={() => setActiveTab('response')}
        >
          Response
        </button>
      </div>

      <div className="trace-content">
        <pre className="json-viewer">
          {JSON.stringify(
            activeTab === 'request' ? trace.request : trace.response,
            null,
            2
          )}
        </pre>
      </div>
    </div>
  );
};

export default TraceDetail;
