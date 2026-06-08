import { useMemo, useState } from 'react';
import {
  useChannelList,
  useManualProbe,
  useRestoreChannel,
  useBatchProbe,
  type ChannelListItem,
} from '@/api/channel';
import { ProbeStatusBadge, type ProbeStatus } from './ProbeStatusBadge';
import { notify } from '@/lib/notify';
import { channelTypeName } from '@/lib/channelType';

type StatusFilter = 'enabled' | 'disabled' | 'all';

function splitGroups(group: string | undefined): string[] {
  if (!group) return [];
  return group
    .split(',')
    .map((g) => g.trim())
    .filter(Boolean);
}

export function ChannelListTable() {
  const { data: channels, isLoading, error } = useChannelList();
  const manualProbe = useManualProbe();
  const restoreChannel = useRestoreChannel();
  const batchProbe = useBatchProbe();

  const [keyword, setKeyword] = useState('');
  const [statusFilter, setStatusFilter] = useState<StatusFilter>('enabled');
  const [typeFilter, setTypeFilter] = useState<string>('all');
  const [groupFilter, setGroupFilter] = useState<string>('all');

  const allTypes = useMemo(() => {
    if (!channels) return [];
    const set = new Map<number, number>();
    channels.forEach((c) => set.set(c.type_raw, (set.get(c.type_raw) ?? 0) + 1));
    return [...set.entries()].sort((a, b) => a[0] - b[0]);
  }, [channels]);

  const allGroups = useMemo(() => {
    if (!channels) return [];
    const set = new Set<string>();
    channels.forEach((c) => splitGroups(c.group).forEach((g) => set.add(g)));
    return [...set].sort();
  }, [channels]);

  const filtered = useMemo<ChannelListItem[]>(() => {
    if (!channels) return [];
    const kw = keyword.trim().toLowerCase();
    return channels.filter((c) => {
      if (statusFilter === 'enabled' && c.status_raw !== 1) return false;
      if (statusFilter === 'disabled' && c.status_raw === 1) return false;
      if (typeFilter !== 'all' && String(c.type_raw) !== typeFilter) return false;
      if (groupFilter !== 'all') {
        const groups = splitGroups(c.group);
        if (!groups.includes(groupFilter)) return false;
      }
      if (kw && !c.name.toLowerCase().includes(kw) && !String(c.id).includes(kw)) return false;
      return true;
    });
  }, [channels, keyword, statusFilter, typeFilter, groupFilter]);

  const handleProbe = (channelId: number) => {
    manualProbe.mutate(channelId, {
      onSuccess: (data) => {
        if (data.success) {
          notify.success(
            `渠道 ${data.channel_id} 探活成功：HTTP ${data.http_status}，耗时 ${data.duration_ms}ms`
          );
        } else {
          notify.error(
            `渠道 ${data.channel_id} 探活失败：HTTP ${data.http_status}${
              data.error_msg ? ' · ' + data.error_msg.slice(0, 120) : ''
            }`
          );
        }
      },
      onError: (err) => {
        notify.error(
          `渠道 ${channelId} 探活请求失败：${err instanceof Error ? err.message : '未知错误'}`
        );
      },
    });
  };

  const handleRestore = (channelId: number) => {
    restoreChannel.mutate(channelId, {
      onSuccess: () => {
        notify.success(`渠道 ${channelId} 已恢复`);
      },
      onError: (err) => {
        notify.error(
          `渠道 ${channelId} 恢复失败：${err instanceof Error ? err.message : '未知错误'}`
        );
      },
    });
  };

  const handleBatchProbe = () => {
    const ids = filtered.filter((c) => c.status_raw === 1).map((c) => c.id);
    if (ids.length === 0) {
      notify.error('当前筛选下没有启用的渠道可探活');
      return;
    }
    if (ids.length > 200) {
      notify.error(`筛选结果 ${ids.length} 个，超过单次上限 200，请缩小范围`);
      return;
    }
    if (!window.confirm(`即将对 ${ids.length} 个启用渠道并发探活（最大并发 8），确认继续？`)) {
      return;
    }
    batchProbe.mutate(ids, {
      onSuccess: (results) => {
        const ok = results.filter((r) => r.success).length;
        const fail = results.filter((r) => !r.skipped && !r.success).length;
        const skip = results.filter((r) => r.skipped).length;
        notify.success(`批量探活完成：成功 ${ok} · 失败 ${fail} · 跳过 ${skip}`);
      },
      onError: (err) => {
        notify.error(`批量探活失败：${err instanceof Error ? err.message : '未知错误'}`);
      },
    });
  };

  if (isLoading) {
    return <div className="p-6 text-center">加载中...</div>;
  }

  if (error) {
    return (
      <div className="p-6 text-center text-red-600">
        加载失败: {error instanceof Error ? error.message : '未知错误'}
      </div>
    );
  }

  if (!channels || channels.length === 0) {
    return <div className="p-6 text-center text-gray-500">暂无渠道数据</div>;
  }

  const inputCls =
    'h-9 px-3 rounded border border-gray-300 text-sm focus:outline-none focus:ring-2 focus:ring-blue-500';

  return (
    <div className="space-y-3">
      <div className="flex flex-wrap items-center gap-2 px-2">
        <input
          type="text"
          value={keyword}
          onChange={(e) => setKeyword(e.target.value)}
          placeholder="搜索 名称 / ID"
          className={`${inputCls} w-56`}
        />
        <select
          value={statusFilter}
          onChange={(e) => setStatusFilter(e.target.value as StatusFilter)}
          className={inputCls}
        >
          <option value="enabled">仅启用</option>
          <option value="disabled">仅禁用</option>
          <option value="all">全部</option>
        </select>
        <select
          value={typeFilter}
          onChange={(e) => setTypeFilter(e.target.value)}
          className={inputCls}
        >
          <option value="all">全部类型</option>
          {allTypes.map(([t, count]) => (
            <option key={t} value={String(t)}>
              {channelTypeName(t)} ({count})
            </option>
          ))}
        </select>
        <select
          value={groupFilter}
          onChange={(e) => setGroupFilter(e.target.value)}
          className={inputCls}
        >
          <option value="all">全部分组</option>
          {allGroups.map((g) => (
            <option key={g} value={g}>
              {g}
            </option>
          ))}
        </select>
        <span className="text-sm text-gray-500">
          {filtered.length} / {channels.length}
        </span>
        <div className="flex-1" />
        <button
          onClick={handleBatchProbe}
          disabled={batchProbe.isPending}
          className="h-9 px-4 rounded bg-blue-600 text-white text-sm hover:bg-blue-700 disabled:bg-gray-400 disabled:cursor-not-allowed"
        >
          {batchProbe.isPending ? '探活中...' : `批量探活筛选结果（${filtered.filter((c) => c.status_raw === 1).length}）`}
        </button>
      </div>

      <div className="overflow-x-auto">
        <table className="min-w-full divide-y divide-gray-200">
          <thead className="bg-gray-50">
            <tr>
              <th className="px-6 py-3 text-left text-xs font-medium text-gray-500 uppercase tracking-wider">
                ID
              </th>
              <th className="px-6 py-3 text-left text-xs font-medium text-gray-500 uppercase tracking-wider">
                名称
              </th>
              <th className="px-6 py-3 text-left text-xs font-medium text-gray-500 uppercase tracking-wider">
                类型
              </th>
              <th className="px-6 py-3 text-left text-xs font-medium text-gray-500 uppercase tracking-wider">
                分组
              </th>
              <th className="px-6 py-3 text-left text-xs font-medium text-gray-500 uppercase tracking-wider">
                状态
              </th>
              <th className="px-6 py-3 text-left text-xs font-medium text-gray-500 uppercase tracking-wider">
                探活状态
              </th>
              <th className="px-6 py-3 text-left text-xs font-medium text-gray-500 uppercase tracking-wider">
                最后探活时间
              </th>
              <th className="px-6 py-3 text-right text-xs font-medium text-gray-500 uppercase tracking-wider">
                操作
              </th>
            </tr>
          </thead>
          <tbody className="bg-white divide-y divide-gray-200">
            {filtered.map((channel) => {
              const isDisabled = channel.status_raw !== 1;
              const isProbePending =
                manualProbe.isPending && manualProbe.variables === channel.id;
              const isRestorePending =
                restoreChannel.isPending && restoreChannel.variables === channel.id;
              const groups = splitGroups(channel.group);

              return (
                <tr key={channel.id} className="hover:bg-gray-50">
                  <td className="px-6 py-4 whitespace-nowrap text-sm text-gray-900">
                    {channel.id}
                  </td>
                  <td className="px-6 py-4 whitespace-nowrap text-sm font-medium">
                    <a
                      href={`/channel/${channel.id}`}
                      className="text-blue-600 hover:text-blue-800 hover:underline"
                    >
                      {channel.name}
                    </a>
                  </td>
                  <td className="px-6 py-4 whitespace-nowrap text-sm text-gray-700">
                    {channelTypeName(channel.type_raw)}
                  </td>
                  <td className="px-6 py-4 text-sm text-gray-600">
                    <div className="flex flex-wrap gap-1 max-w-xs">
                      {groups.length === 0 ? (
                        <span className="text-gray-400">-</span>
                      ) : (
                        groups.map((g) => (
                          <span
                            key={g}
                            className="inline-block px-2 py-0.5 rounded bg-gray-100 text-gray-700 text-xs"
                          >
                            {g}
                          </span>
                        ))
                      )}
                    </div>
                  </td>
                  <td className="px-6 py-4 whitespace-nowrap text-sm">
                    <span
                      className={`inline-flex items-center px-2.5 py-0.5 rounded-full text-xs font-medium ${
                        isDisabled
                          ? 'bg-gray-100 text-gray-800'
                          : 'bg-green-100 text-green-800'
                      }`}
                    >
                      {isDisabled ? '已禁用' : '正常'}
                    </span>
                  </td>
                  <td className="px-6 py-4 whitespace-nowrap text-sm">
                    {channel.last_probe_status ? (
                      <ProbeStatusBadge
                        status={channel.last_probe_status as ProbeStatus}
                      />
                    ) : (
                      <span className="text-gray-400">未探活</span>
                    )}
                  </td>
                  <td className="px-6 py-4 whitespace-nowrap text-sm text-gray-500">
                    {channel.last_probe_ts
                      ? new Date(channel.last_probe_ts).toLocaleString('zh-CN')
                      : '-'}
                  </td>
                  <td className="px-6 py-4 whitespace-nowrap text-right text-sm font-medium">
                    <div className="flex justify-end gap-2">
                      <button
                        onClick={() => handleProbe(channel.id)}
                        disabled={isProbePending || isDisabled}
                        className="text-blue-600 hover:text-blue-800 disabled:text-gray-400 disabled:cursor-not-allowed"
                      >
                        {isProbePending ? '探活中...' : '探活'}
                      </button>
                      {isDisabled && (
                        <button
                          onClick={() => handleRestore(channel.id)}
                          disabled={isRestorePending}
                          className="text-green-600 hover:text-green-800 disabled:text-gray-400 disabled:cursor-not-allowed"
                        >
                          {isRestorePending ? '恢复中...' : '恢复'}
                        </button>
                      )}
                    </div>
                  </td>
                </tr>
              );
            })}
          </tbody>
        </table>
      </div>
    </div>
  );
}
