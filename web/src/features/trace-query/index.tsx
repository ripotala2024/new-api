import React, { useState } from 'react';
import { getServerErrorMessage } from '@/lib/server-error-message';
import { fetchTraces } from './api';
import type { TraceQueryResponse, TraceListParams } from './types';
import TraceList from './components/TraceList';

const TraceQueryPage: React.FC = () => {
  const [filters, setFilters] = useState<TraceListParams>({
    limit: 100,
  });
  const [data, setData] = useState<TraceQueryResponse | null>(null);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const handleSearch = async () => {
    setLoading(true);
    setError(null);
    try {
      const result = await fetchTraces(filters);
      setData(result);
    } catch (err) {
      // 提取服务端文案而不是 err.message：原先一律显示「Failed to fetch traces」，
      // 把「未鉴权」「OSS 未配置」「对象列举超限」全都压成同一句，排障时无从下手。
      setError(getServerErrorMessage(err, 'Failed to fetch traces'));
    } finally {
      setLoading(false);
    }
  };

  const updateFilter = (key: keyof TraceListParams, value: any) => {
    setFilters(prev => ({ ...prev, [key]: value }));
  };

  return (
    <div className="trace-query-page">
      <h1>Trace Query</h1>

      <div className="trace-filters">
        <div className="filter-row">
          <label>
            Token ID:
            <input
              type="number"
              value={filters.token_id || ''}
              onChange={(e) => updateFilter('token_id', e.target.value ? parseInt(e.target.value) : undefined)}
              placeholder="Optional"
            />
          </label>

          <label>
            Token Name:
            <input
              type="text"
              value={filters.token_name || ''}
              onChange={(e) => updateFilter('token_name', e.target.value || undefined)}
              placeholder="Partial match"
            />
          </label>

          <label>
            Token Key:
            <input
              type="text"
              value={filters.token_key || ''}
              onChange={(e) => updateFilter('token_key', e.target.value || undefined)}
              placeholder="Partial match"
            />
          </label>
        </div>

        <div className="filter-row">
          <label>
            Session ID:
            <input
              type="text"
              value={filters.session_id || ''}
              onChange={(e) => updateFilter('session_id', e.target.value || undefined)}
              placeholder="Optional"
            />
          </label>

          <label>
            Start Time (Unix):
            <input
              type="number"
              value={filters.start_time || ''}
              onChange={(e) => updateFilter('start_time', e.target.value ? parseInt(e.target.value) : undefined)}
              placeholder="Optional"
            />
          </label>

          <label>
            End Time (Unix):
            <input
              type="number"
              value={filters.end_time || ''}
              onChange={(e) => updateFilter('end_time', e.target.value ? parseInt(e.target.value) : undefined)}
              placeholder="Optional"
            />
          </label>

          <label>
            Limit:
            <input
              type="number"
              value={filters.limit || 100}
              onChange={(e) => updateFilter('limit', e.target.value ? parseInt(e.target.value) : 100)}
              min="1"
              max="1000"
            />
          </label>
        </div>

        <button onClick={handleSearch} disabled={loading}>
          {loading ? 'Searching...' : 'Search'}
        </button>
      </div>

      {error && (
        <div className="trace-error">
          Error: {error}
        </div>
      )}

      {data && (
        <>
          {data.pending_hint && (
            <div className="trace-hint">
              ℹ️ {data.pending_hint}
            </div>
          )}

          {data.message && data.source === 'unconfigured' && (
            <div className="trace-warning">
              ⚠️ {data.message}
            </div>
          )}

          <TraceList traces={data.traces} />
        </>
      )}
    </div>
  );
};

export default TraceQueryPage;
