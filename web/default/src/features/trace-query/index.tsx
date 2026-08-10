import React, { useState } from 'react';
import { fetchTraces } from './api';
import type { TraceRecord } from './types';
import TraceList from './components/TraceList';
import './styles.css';

const TraceQuery: React.FC = () => {
  const [tokenId, setTokenId] = useState('');
  const [sessionId, setSessionId] = useState('');
  const [traces, setTraces] = useState<TraceRecord[]>([]);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState('');

  const handleQuery = async () => {
    if (!tokenId || !sessionId) {
      setError('Please enter both Token ID and Session ID');
      return;
    }

    setLoading(true);
    setError('');

    try {
      const data = await fetchTraces(tokenId, sessionId, 100);
      setTraces(data.traces || []);

      if (data.traces.length === 0) {
        setError('No traces found for this token and session');
      }
    } catch (err: any) {
      setError(err.message);
      setTraces([]);
    } finally {
      setLoading(false);
    }
  };

  return (
    <div className="trace-query-container">
      <h1>Token Session Trace Query</h1>

      <div className="query-form">
        <div className="form-row">
          <input
            type="text"
            placeholder="Token ID"
            value={tokenId}
            onChange={(e) => setTokenId(e.target.value)}
            disabled={loading}
          />
          <input
            type="text"
            placeholder="Session ID"
            value={sessionId}
            onChange={(e) => setSessionId(e.target.value)}
            disabled={loading}
          />
          <button type="button" onClick={handleQuery} disabled={loading}>
            {loading ? 'Querying...' : 'Query'}
          </button>
        </div>
      </div>

      {error && (
        <div className="error-message">{error}</div>
      )}

      {traces.length > 0 && <TraceList traces={traces} />}
    </div>
  );
};

export default TraceQuery;
