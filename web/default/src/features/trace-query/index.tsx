import React, { useState } from 'react';
import { fetchTraces, fetchTraceList } from './api';
import type { TraceRecord, TraceListParams } from './types';
import TraceList from './components/TraceList';
import './styles.css';

const TraceQuery: React.FC = () => {
  const [tokenId, setTokenId] = useState('');
  const [tokenName, setTokenName] = useState('');
  const [tokenKey, setTokenKey] = useState('');
  const [sessionId, setSessionId] = useState('');
  const [traces, setTraces] = useState<TraceRecord[]>([]);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState('');
  const [source, setSource] = useState('');
  const [pendingHint, setPendingHint] = useState('');

  const handleQuery = async () => {
    if (!tokenId && !tokenName && !tokenKey && !sessionId) {
      setError('Please enter at least one search criterion');
      return;
    }

    setLoading(true);
    setError('');
    setPendingHint('');

    try {
      const params: TraceListParams = {
        limit: 100,
      };

      if (tokenId) params.token_id = parseInt(tokenId, 10);
      if (tokenName) params.token_name = tokenName;
      if (tokenKey) params.token_key = tokenKey;
      if (sessionId) params.session_id = sessionId;

      const data = await fetchTraceList(params);

      setTraces(data.traces || []);
      setSource(data.source || '');
      setPendingHint(data.pending_hint || '');

      if (data.traces.length === 0) {
        setError(data.message || 'No traces found');
      }
    } catch (err: any) {
      setError(err.message);
      setTraces([]);
    } finally {
      setLoading(false);
    }
  };

  const handleClear = () => {
    setTokenId('');
    setTokenName('');
    setTokenKey('');
    setSessionId('');
    setTraces([]);
    setError('');
    setPendingHint('');
    setSource('');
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
            placeholder="Token Name"
            value={tokenName}
            onChange={(e) => setTokenName(e.target.value)}
            disabled={loading}
          />
          <input
            type="text"
            placeholder="Token Key"
            value={tokenKey}
            onChange={(e) => setTokenKey(e.target.value)}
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
          <button type="button" onClick={handleClear} disabled={loading}>
            Clear
          </button>
        </div>
      </div>

      {pendingHint && (
        <div className="pending-hint">{pendingHint}</div>
      )}

      {error && (
        <div className="error-message">{error}</div>
      )}

      {source && (
        <div className="source-info">Source: {source}</div>
      )}

      {traces.length > 0 && <TraceList traces={traces} />}
    </div>
  );
};

export default TraceQuery;
