import React, { useState, useMemo } from 'react';
import { useQuery } from '@tanstack/react-query';
import { balanceApi, UpstreamStation } from '../../api/balanceApi';
import { StationCard } from './StationCard';
import { ThresholdEditModal } from './ThresholdEditModal';
import './balance.css';

export function BalancePage() {
  const [editingStation, setEditingStation] = useState<UpstreamStation | null>(null);

  const { data, isLoading, isError, error, refetch } = useQuery({
    queryKey: ['balance-stations'],
    queryFn: balanceApi.fetchStations,
    refetchInterval: 60_000,       // 每分钟自动刷新
    staleTime: 55_000,             // 略小于轮询间隔，避免 refetchOnWindowFocus 叠加请求
    refetchOnWindowFocus: false,   // 轮询场景下不需要聚焦时额外请求
  });

  const sortedStations = useMemo(() => {
    if (!data) return [];

    const order = {
      insufficient: 0,
      warning: 1,
      sufficient: 2,
      unknown: 3,
    };

    return [...data].sort((a, b) => {
      const aStatus = a.latest_balance?.status || 'unknown';
      const bStatus = b.latest_balance?.status || 'unknown';
      return order[aStatus] - order[bStatus];
    });
  }, [data]);

  if (isLoading) {
    return <div className="loading">加载中...</div>;
  }

  if (isError) {
    return (
      <div className="error-state">
        <p>加载失败：{error instanceof Error ? error.message : '未知错误'}</p>
        <button className="btn btn-secondary" onClick={() => refetch()}>重试</button>
      </div>
    );
  }

  return (
    <div className="balance-page">
      <div className="page-header">
        <h1>余额监控</h1>
        <button className="btn btn-secondary" onClick={() => refetch()}>
          刷新
        </button>
      </div>

      <div className="station-list">
        {sortedStations.length === 0 ? (
          <div className="empty-state">
            暂无站点数据
          </div>
        ) : (
          sortedStations.map((station) => (
            <StationCard
              key={station.id}
              station={station}
              onConfigureThreshold={setEditingStation}
            />
          ))
        )}
      </div>

      {editingStation && (
        <ThresholdEditModal
          station={editingStation}
          onClose={() => setEditingStation(null)}
        />
      )}
    </div>
  );
}
