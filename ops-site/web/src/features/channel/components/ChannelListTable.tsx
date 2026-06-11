import { useMemo, useState } from 'react';
import { type ColumnDef, type SortingState } from '@tanstack/react-table';
import {
  useChannelList,
  useManualProbe,
  useRestoreChannel,
  useBatchProbe,
  type ChannelListItem,
} from '@/api/channel';
import { ProbeStatusBadge, type ProbeStatus } from './ProbeStatusBadge';
import { notify } from '@/lib/notify';
import { confirm } from '@/lib/confirm';
import { channelTypeName } from '@/lib/channelType';
import { DataTable } from '@/components/composite/DataTable';
import { FilterBar } from '@/components/composite/FilterBar';
import { Button } from '@/components/ui/button';
import { Badge } from '@/components/ui/badge';
import { BASE_PATH } from '@/lib/env';

import {
  DEFAULT_CHANNEL_FILTERS,
  type ChannelFilters,
  type StatusFilter,
} from '../filters';

interface ChannelListTableProps {
  // 路由层注入 SPA 导航；未注入时回退为带 BASE_PATH 的整页跳转（独立渲染/测试场景）。
  onOpenDetail?: (id: number) => void;
  // 受控筛选（路由层把状态放进 URL search params）；不传则组件内部自管。
  filters?: ChannelFilters;
  onFiltersChange?: (next: ChannelFilters) => void;
}

function splitGroups(group: string | undefined): string[] {
  if (!group) return [];
  return group
    .split(',')
    .map((g) => g.trim())
    .filter(Boolean);
}

export function ChannelListTable({ onOpenDetail, filters, onFiltersChange }: ChannelListTableProps = {}) {
  const { data: channels, isLoading, error, refetch } = useChannelList();
  const manualProbe = useManualProbe();
  const restoreChannel = useRestoreChannel();
  const batchProbe = useBatchProbe();

  const [internalFilters, setInternalFilters] = useState<ChannelFilters>(DEFAULT_CHANNEL_FILTERS);
  const { keyword, status: statusFilter, type: typeFilter, group: groupFilter } = filters ?? internalFilters;
  const updateFilters = (patch: Partial<ChannelFilters>) => {
    const next = { ...(filters ?? internalFilters), ...patch };
    if (onFiltersChange) onFiltersChange(next);
    else setInternalFilters(next);
  };
  const [sorting, setSorting] = useState<SortingState>([]);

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

  const enabledCount = useMemo(
    () => filtered.filter((c) => c.status_raw === 1).length,
    [filtered],
  );

  const handleProbe = (channelId: number) => {
    manualProbe.mutate(channelId, {
      onSuccess: (data) => {
        if (data.success) {
          notify.success(
            `渠道 ${data.channel_id} 探活成功：HTTP ${data.http_status}，耗时 ${data.duration_ms}ms`,
          );
        } else {
          notify.error(
            `渠道 ${data.channel_id} 探活失败：HTTP ${data.http_status}${
              data.error_msg ? ' · ' + data.error_msg.slice(0, 120) : ''
            }`,
          );
        }
      },
      onError: (err) => {
        notify.error(
          `渠道 ${channelId} 探活请求失败：${err instanceof Error ? err.message : '未知错误'}`,
        );
      },
    });
  };

  const handleRestore = async (channelId: number) => {
    // 恢复是写主站的操作（走 admin API + 审计），与令牌禁用/启用同标准：必确认
    const ok = await confirm({
      title: '恢复渠道',
      message: `确定恢复渠道 ${channelId}？恢复后将重新进入调度。`,
      confirmText: '恢复',
    });
    if (!ok) return;
    restoreChannel.mutate(channelId, {
      onSuccess: () => {
        notify.success(`渠道 ${channelId} 已恢复`);
      },
      onError: (err) => {
        notify.error(
          `渠道 ${channelId} 恢复失败：${err instanceof Error ? err.message : '未知错误'}`,
        );
      },
    });
  };

  const handleBatchProbe = async () => {
    const ids = filtered.filter((c) => c.status_raw === 1).map((c) => c.id);
    if (ids.length === 0) {
      notify.error('当前筛选下没有启用的渠道可探活');
      return;
    }
    if (ids.length > 200) {
      notify.error(`筛选结果 ${ids.length} 个，超过单次上限 200，请缩小范围`);
      return;
    }
    const ok = await confirm({
      title: '批量探活',
      message: `即将对 ${ids.length} 个启用渠道并发探活（最大并发 8），确认继续？`,
      confirmText: '开始探活',
    });
    if (!ok) return;
    batchProbe.mutate(ids, {
      onSuccess: (results) => {
        const succeeded = results.filter((r) => r.success).length;
        const fail = results.filter((r) => !r.skipped && !r.success).length;
        const skip = results.filter((r) => r.skipped).length;
        notify.success(`批量探活完成：成功 ${succeeded} · 失败 ${fail} · 跳过 ${skip}`);
      },
      onError: (err) => {
        notify.error(`批量探活失败：${err instanceof Error ? err.message : '未知错误'}`);
      },
    });
  };

  const columns = useMemo<ColumnDef<ChannelListItem>[]>(
    () => [
      {
        accessorKey: 'id',
        header: 'ID',
        cell: ({ row }) => <span className="text-slate-900">{row.original.id}</span>,
      },
      {
        accessorKey: 'name',
        header: '名称',
        cell: ({ row }) => (
          <a
            href={`${BASE_PATH}/channel/${row.original.id}`}
            onClick={(e) => {
              // 修饰键/中键保持浏览器原生行为（新标签页等）
              if (!onOpenDetail || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
              e.preventDefault();
              onOpenDetail(row.original.id);
            }}
            className="font-medium text-blue-600 hover:text-blue-800 hover:underline"
          >
            {row.original.name}
          </a>
        ),
      },
      {
        accessorKey: 'type_raw',
        header: '类型',
        cell: ({ row }) => (
          <span className="text-slate-700">{channelTypeName(row.original.type_raw)}</span>
        ),
      },
      {
        id: 'group',
        header: '分组',
        enableSorting: false,
        cell: ({ row }) => {
          const groups = splitGroups(row.original.group);
          return (
            <div className="flex max-w-xs flex-wrap gap-1">
              {groups.length === 0 ? (
                <span className="text-slate-400">-</span>
              ) : (
                groups.map((g) => (
                  <Badge key={g} variant="secondary">
                    {g}
                  </Badge>
                ))
              )}
            </div>
          );
        },
      },
      {
        accessorKey: 'status_raw',
        header: '状态',
        cell: ({ row }) => {
          const isDisabled = row.original.status_raw !== 1;
          return (
            <Badge variant={isDisabled ? 'secondary' : 'success'}>
              {isDisabled ? '已禁用' : '正常'}
            </Badge>
          );
        },
      },
      {
        id: 'probe_status',
        header: '探活状态',
        enableSorting: false,
        cell: ({ row }) =>
          row.original.last_probe_status ? (
            <ProbeStatusBadge status={row.original.last_probe_status as ProbeStatus} />
          ) : (
            <span className="text-slate-400">未探活</span>
          ),
      },
      {
        accessorKey: 'last_probe_ts',
        header: '最后探活时间',
        cell: ({ row }) => (
          <span className="text-slate-500">
            {row.original.last_probe_ts
              ? new Date(row.original.last_probe_ts).toLocaleString('zh-CN')
              : '-'}
          </span>
        ),
      },
      {
        id: 'actions',
        header: () => <span className="block text-right">操作</span>,
        enableSorting: false,
        cell: ({ row }) => {
          const channel = row.original;
          const isDisabled = channel.status_raw !== 1;
          const isProbePending =
            manualProbe.isPending && manualProbe.variables === channel.id;
          const isRestorePending =
            restoreChannel.isPending && restoreChannel.variables === channel.id;
          return (
            <div className="flex justify-end gap-1">
              <Button
                variant="link"
                size="sm"
                onClick={() => handleProbe(channel.id)}
                disabled={isProbePending || isDisabled}
              >
                {isProbePending ? '探活中...' : '探活'}
              </Button>
              {isDisabled && (
                <Button
                  variant="link"
                  size="sm"
                  className="text-green-600 hover:text-green-800"
                  onClick={() => handleRestore(channel.id)}
                  disabled={isRestorePending}
                >
                  {isRestorePending ? '恢复中...' : '恢复'}
                </Button>
              )}
            </div>
          );
        },
      },
    ],
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [manualProbe.isPending, manualProbe.variables, restoreChannel.isPending, restoreChannel.variables, onOpenDetail],
  );

  return (
    <div className="space-y-3">
      <FilterBar
        search={{ value: keyword, onChange: (v) => updateFilters({ keyword: v }), placeholder: '搜索 名称 / ID' }}
        tabs={[
          {
            value: statusFilter,
            onChange: (v) => updateFilters({ status: v as StatusFilter }),
            options: [
              { label: '仅启用', value: 'enabled' },
              { label: '仅禁用', value: 'disabled' },
              { label: '全部', value: 'all' },
            ],
          },
        ]}
        selects={[
          {
            value: typeFilter === 'all' ? '' : typeFilter,
            onChange: (v) => updateFilters({ type: v || 'all' }),
            placeholder: '全部类型',
            options: allTypes.map(([t, count]) => ({
              label: `${channelTypeName(t)} (${count})`,
              value: String(t),
            })),
          },
          {
            value: groupFilter === 'all' ? '' : groupFilter,
            onChange: (v) => updateFilters({ group: v || 'all' }),
            placeholder: '全部分组',
            options: allGroups.map((g) => ({ label: g, value: g })),
          },
        ]}
      >
        <span className="text-sm text-slate-500">
          {filtered.length} / {channels?.length ?? 0}
        </span>
        <div className="flex-1" />
        <Button onClick={handleBatchProbe} disabled={batchProbe.isPending}>
          {batchProbe.isPending ? '探活中...' : `批量探活筛选结果（${enabledCount}）`}
        </Button>
      </FilterBar>

      <div className="overflow-x-auto rounded-xl border border-slate-200 bg-white">
        <DataTable
          columns={columns}
          data={filtered}
          rowKey={(c) => c.id}
          sorting={sorting}
          onSortingChange={setSorting}
          loading={isLoading}
          error={!!error}
          emptyMessage={error ? '加载失败' : '暂无渠道数据'}
          onRetry={() => refetch()}
        />
      </div>
    </div>
  );
}
