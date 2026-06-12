import { useQuery } from '@tanstack/react-query';
import { AlertCircle } from 'lucide-react';
import { getChannelDetail } from '../api';
import { DiffField } from './DiffField';
import { ModelsDiff } from './ModelsDiff';
import { ErrorPanel } from '@/features/channel-errors/components/ErrorPanel';
import { PageHeader } from '@/components/composite/PageHeader';
import { EmptyState } from '@/components/composite/EmptyState';
import { Skeleton } from '@/components/ui/skeleton';

interface ChannelDetailPageProps {
  channelId: number;
}

export function ChannelDetailPage({ channelId }: ChannelDetailPageProps) {
  const { data, isLoading, error, refetch } = useQuery({
    queryKey: ['channelDetail', channelId],
    queryFn: () => getChannelDetail(channelId),
  });

  if (isLoading) {
    return (
      <div className="space-y-4 p-6">
        <Skeleton className="h-9 w-72" />
        <div className="grid grid-cols-2 gap-6">
          <Skeleton className="h-80 w-full rounded-xl" />
          <Skeleton className="h-80 w-full rounded-xl" />
        </div>
      </div>
    );
  }

  if (error) {
    return (
      <div className="p-6">
        <PageHeader backTo="/channel" backLabel="返回渠道列表" title="渠道详情" />
        <div className="rounded-xl border border-slate-200 bg-white">
          <EmptyState
            variant="error"
            message={`加载失败：${(error as Error).message}`}
            onRetry={() => refetch()}
          />
        </div>
      </div>
    );
  }

  if (!data || !data.system) {
    return (
      <div className="p-6">
        <PageHeader backTo="/channel" backLabel="返回渠道列表" title="渠道详情" />
        <div className="rounded-xl border border-slate-200 bg-white">
          <EmptyState message="渠道不存在" />
        </div>
      </div>
    );
  }

  const { system, upstream, last_probe_ts } = data;

  return (
    <div className="p-6">
      <PageHeader
        backTo="/channel"
        backLabel="返回渠道列表"
        title={`渠道详情：${system.name}`}
        subtitle={`渠道 ID ${system.id}`}
      />

      {/* 双栏布局 */}
      <div className="grid grid-cols-2 gap-6">
        {/* 左栏：系统侧 */}
        <div className="bg-white rounded-lg shadow p-6">
          <h2 className="text-lg font-semibold mb-4">系统侧（主站）</h2>

          <DiffField label="ID" systemValue={system.id} upstreamValue={null} />
          <DiffField label="名称" systemValue={system.name} upstreamValue={null} />
          <DiffField label="类型" systemValue={system.type} upstreamValue={null} />
          <DiffField label="Base URL" systemValue={system.base_url} upstreamValue={null} />
          <DiffField label="分组" systemValue={system.group} upstreamValue={null} />
          <DiffField label="优先级" systemValue={system.priority} upstreamValue={null} />
          <DiffField label="权重" systemValue={system.weight} upstreamValue={null} />

          <div className="py-3">
            <div className="text-sm font-medium text-gray-700 mb-2">模型列表</div>
            <ModelsDiff systemModels={system.models} upstreamModels={upstream?.models ?? null} />
          </div>
        </div>

        {/* 右栏：上游侧 */}
        <div className="bg-white rounded-lg shadow p-6">
          <h2 className="text-lg font-semibold mb-4">
            上游侧
            {last_probe_ts && (
              <span className="text-sm text-gray-500 ml-2">
                最近探活：{new Date(last_probe_ts).toLocaleString('zh-CN')}
              </span>
            )}
          </h2>

          {upstream ? (
            <>
              <DiffField label="Region" systemValue={null} upstreamValue={upstream.region || null} />

              {upstream.rate_limit && (
                <>
                  <DiffField label="RPM 限制" systemValue={null} upstreamValue={upstream.rate_limit.rpm} />
                  <DiffField label="TPM 限制" systemValue={null} upstreamValue={upstream.rate_limit.tpm} />
                  <DiffField label="并发限制" systemValue={null} upstreamValue={upstream.rate_limit.concurrent} />
                </>
              )}
            </>
          ) : (
            <div className="flex flex-col items-center justify-center h-64 text-gray-500">
              <AlertCircle className="w-12 h-12 mb-4" />
              <p className="text-lg font-medium">暂无探活数据</p>
              <p className="text-sm">请等待自动探活或手动触发探活</p>
            </div>
          )}
        </div>
      </div>

      {/* 错误统计面板 */}
      <div className="mt-8">
        <h2 className="text-xl font-semibold mb-4">错误统计</h2>
        <ErrorPanel channelId={channelId} />
      </div>
    </div>
  );
}
